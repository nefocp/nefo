package api

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	"github.com/nefocp/nefo/internal/monitor"
	"github.com/nefocp/nefo/internal/seccheck"
)

// reportSeenKey keeps the security check's open problems ("id hash") at the
// last daily report, to say which ones are new.
const reportSeenKey = "daily_report_seccheck"

// reportFacts fills the daily report (monitor/report.go) with what the
// panel knows about d.Since to d.Until: monitored websites, certificates,
// backups, sign-ins, the security check, operating system updates and
// malware scans. It reads the database and the last results of each tool;
// only the SSH sign-ins run a program (journalctl, for the 24 hours).
func (s *Server) reportFacts(ctx context.Context, d *monitor.ReportData, commit bool) error {
	sites, err := s.store.ListSites(ctx)
	if err != nil {
		return err
	}
	names := map[int64]string{}
	for _, site := range sites {
		names[site.ID] = site.Domain
		// Certificates: the panel's own Let's Encrypt and uploaded ones.
		if site.SSL && !site.CertNotAfter.IsZero() {
			if days := int(time.Until(site.CertNotAfter).Hours() / 24); days <= 14 {
				d.Certs = append(d.Certs, monitor.Expiring{Name: site.Domain, Days: days})
			}
		}
		if m, err := s.store.MalwareScan(ctx, site.ID); err == nil && !m.FinishedAt.Before(d.Since) {
			d.MalwareScans++
			var findings []json.RawMessage
			if json.Unmarshal([]byte(m.Findings), &findings) == nil && len(findings) > 0 {
				d.Malware = append(d.Malware, monitor.Count{Name: site.Domain, N: len(findings)})
			}
		}
	}
	sort.Slice(d.Certs, func(i, j int) bool { return d.Certs[i].Days < d.Certs[j].Days })

	// Monitored websites with failed checks.
	if mons, err := s.store.SiteMonitors(ctx); err == nil {
		for _, m := range mons {
			if !m.Enabled || names[m.SiteID] == "" {
				continue
			}
			d.Monitored++
			st, err := s.store.UptimeStats(ctx, m.SiteID, d.Since)
			if err != nil || st.Checks == 0 || st.Up == st.Checks {
				continue
			}
			f := monitor.SiteFailures{Domain: names[m.SiteID], Uptime: float64(st.Up) * 100 / float64(st.Checks), Failed: st.Checks - st.Up}
			if now, ok := s.uptime.Status(m.SiteID); ok && now.State == "down" {
				f.DownNow = true
			}
			d.Sites = append(d.Sites, f)
		}
		sort.Slice(d.Sites, func(i, j int) bool { return d.Sites[i].Uptime < d.Sites[j].Uptime })
	}

	// Backups and restores, and panel sign-ins, from the activity log.
	if entries, err := s.store.AuditSince(ctx, d.Since, 5000, "backup_created", "backup_failed", "restore_failed", "login", "login_failed"); err == nil {
		panel := map[[2]string]int{}
		for _, e := range entries {
			switch e.Action {
			case "backup_created":
				d.Backups++
			case "backup_failed", "restore_failed":
				d.BackupsFailed = append(d.BackupsFailed, e.Detail)
			case "login":
				panel[[2]string{e.Username, e.IP}]++
			case "login_failed":
				d.PanelFailed++
			}
		}
		d.PanelLogins = loginCounts(panel)
	}

	// SSH sign-ins, from the SSH server's journal.
	if s.hosting.Supported() {
		jctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		logins, _, err := s.procsManager().SSHJournal(jctx, "", d.Since)
		cancel()
		if err == nil {
			d.SSHRead = true
			ssh := map[[2]string]int{}
			for _, l := range logins {
				if l.Result == "accepted" {
					ssh[[2]string{l.User, l.IP}]++
				} else {
					d.SSHFailed++
				}
			}
			d.SSHLogins = loginCounts(ssh)
		}
	}

	// The security check's open problems, and those new since the last
	// report.
	if rep, err := s.seccheck().Last(ctx); err == nil && rep != nil {
		d.SecChecked = true
		var seen []string
		raw, _ := s.store.Setting(ctx, reportSeenKey)
		before := map[string]bool{}
		var old []string
		if json.Unmarshal([]byte(raw), &old) == nil {
			for _, k := range old {
				before[k] = true
			}
		}
		for _, f := range rep.Findings {
			if f.Accepted || f.Severity == seccheck.Info {
				continue
			}
			if f.Severity == seccheck.Critical {
				d.SecCritical++
			} else {
				d.SecWarns++
			}
			key := f.ID + " " + f.Hash
			seen = append(seen, key)
			if !before[key] {
				d.SecNew = append(d.SecNew, seccheck.Title(f))
			}
		}
		if commit {
			b, _ := json.Marshal(seen)
			s.store.SetSetting(ctx, reportSeenKey, string(b))
		}
	}

	// Operating system updates, from the last check (never apt itself).
	if u := s.systools.Updates(ctx); u.CheckedAt != nil {
		d.UpdatesChecked = true
		d.Updates, d.SecUpdates, d.RebootNeeded = len(u.Packages), u.Security, u.Reboot.Required
	}
	return nil
}

// loginCounts lists sign-ins by user and address, the most first.
func loginCounts(m map[[2]string]int) []monitor.LoginCount {
	out := make([]monitor.LoginCount, 0, len(m))
	for k, n := range m {
		out = append(out, monitor.LoginCount{User: k[0], IP: k[1], Count: n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].User+out[i].IP < out[j].User+out[j].IP
	})
	return out
}
