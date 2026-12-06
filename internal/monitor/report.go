package monitor

// The daily report: one short message a day, at the hour the administrator
// chose, through the channels they chose, about the last 24 hours. Off by
// default. The monitor knows the server's load and the domains; the rest
// (websites, backups, sign-ins, the security check, updates, malware scans)
// comes from the panel through ReportSource.

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/nefocp/nefo/internal/usererr"
	"github.com/nefocp/nefo/internal/version"
)

const (
	defaultReportHour = 8
	reportLastKey     = "daily_report_last" // the day (YYYY-MM-DD, server time) of the last report sent
	reportSourceLimit = 2 * time.Minute     // to gather the report's facts
	// reportLimit is the length of a report with the server's name in front
	// ("[name] "), in UTF-16 code units: Discord's limit, the smallest of
	// the channels (Slack 4000, Telegram 4096).
	reportLimit  = discordLimit
	certsWithin  = 14 // days: certificates ending sooner are in the report
	domainWithin = 30 // days: domains ending sooner are in the report
)

// The channels a report can go to.
var reportChannels = []string{"telegram", "email", "discord", "slack", "webhook"}

// validateReport checks the daily report's settings.
func (s *Settings) validateReport() error {
	if s.ReportHour < 0 || s.ReportHour > 23 || len(s.ReportChannels) > len(reportChannels) {
		return usererr.New("invalid_report")
	}
	seen := map[string]bool{}
	for _, c := range s.ReportChannels {
		if !slices.Contains(reportChannels, c) || seen[c] {
			return usererr.New("invalid_report")
		}
		seen[c] = true
	}
	return nil
}

// Expiring is a certificate or a domain that ends within some days (0 or
// less: it has ended).
type Expiring struct {
	Name string
	Days int
}

// SiteFailures is a monitored website whose checks failed in the period.
type SiteFailures struct {
	Domain  string
	Uptime  float64 // percent of the checks that found it up
	Failed  int     // failed checks
	DownNow bool
}

// LoginCount is the sign-ins of one user from one address.
type LoginCount struct {
	User, IP string
	Count    int
}

// Count is a name and a number, such as a website and its malware findings.
type Count struct {
	Name string
	N    int
}

// ReportData is what the daily report says. The monitor fills the server's
// load and the domains; ReportSource the rest. A part the panel couldn't
// find out stays at its zero value and is left out.
type ReportData struct {
	Since, Until time.Time

	// The server: load averages and peaks over the period, from the
	// history; disk and swap now.
	Health                         bool // the history has samples in the period
	CPUAvg, CPUMax, MemAvg, MemMax float64
	DiskPct                        float64
	DiskFree                       uint64
	SwapUsed, SwapTotal            uint64

	Monitored int            // websites with monitoring on
	Sites     []SiteFailures // those with failed checks
	Certs     []Expiring     // certificates ending within certsWithin days
	Domains   []Expiring     // domains ending within domainWithin days

	Backups       int      // backups made
	BackupsFailed []string // what failed: websites, databases

	PanelLogins []LoginCount
	PanelFailed int
	SSHRead     bool // the SSH log could be read
	SSHLogins   []LoginCount
	SSHFailed   int

	SecChecked            bool // the security check has run
	SecCritical, SecWarns int
	SecNew                []string // titles of the problems that are new since the last report

	UpdatesChecked bool
	Updates        int // packages
	SecUpdates     int
	RebootNeeded   bool

	MalwareScans int     // websites scanned in the period
	Malware      []Count // those with findings
}

// ReportSource fills a report's facts about the period. commit is false for
// a test report: the source must not remember what it reported (the new
// security problems).
type ReportSource func(ctx context.Context, d *ReportData, commit bool) error

// SetReportSource gives the monitor the panel's facts for the daily report.
func (m *Monitor) SetReportSource(src ReportSource) { m.report = src }

// buildReport gathers the report for the 24 hours before now.
func (m *Monitor) buildReport(ctx context.Context, now time.Time, commit bool) ReportData {
	d := ReportData{Since: now.Add(-24 * time.Hour), Until: now}
	if sum, err := m.store.MetricSummary(ctx, d.Since); err == nil && sum.Seconds > 0 {
		d.Health = true
		d.CPUAvg, d.CPUMax, d.MemAvg, d.MemMax = sum.CPUAvg, sum.CPUMax, sum.MemAvg, sum.MemMax
	}
	if st, err := m.sys.Stats(); err == nil && st.Supported {
		d.DiskPct = pct(st.DiskUsed, st.DiskTotal)
		d.DiskFree = st.DiskTotal - st.DiskUsed
		d.SwapUsed, d.SwapTotal = st.SwapUsed, st.SwapTotal
	}
	if dom, err := m.ExpiringDomains(ctx, now, domainWithin); err == nil {
		d.Domains = dom
	}
	if m.report != nil {
		sctx, cancel := context.WithTimeout(ctx, reportSourceLimit)
		if err := m.report(sctx, &d, commit); err != nil {
			m.log.Warn("daily report: gather", "err", err)
		}
		cancel()
	}
	return d
}

// dailyReport sends the report when its hour has come and it was not sent
// today. The day is saved first, so a restart in that hour doesn't send it
// twice.
func (m *Monitor) dailyReport(ctx context.Context, now time.Time) {
	now = now.In(m.zone.location())
	s, err := m.settings(ctx)
	if err != nil || !s.Report || !s.HasChannel() || now.Hour() != s.ReportHour {
		return
	}
	day := now.Format("2006-01-02")
	if last, _ := m.store.Setting(ctx, reportLastKey); last == day {
		return
	}
	if err := m.store.SetSetting(ctx, reportLastKey, day); err != nil {
		m.log.Warn("daily report", "err", err)
		return
	}
	for ch, r := range m.sendReport(ctx, s, m.buildReport(ctx, now, true)) {
		if !r.OK {
			m.log.Warn("daily report not sent", "channel", ch, "err", r.Error, "detail", r.Detail)
		}
	}
}

// TestReport sends the report of the last 24 hours now, through the
// report's channels, and returns one result per channel.
func (m *Monitor) TestReport(ctx context.Context) map[string]TestResult {
	s, _ := m.settings(ctx)
	return m.sendReport(ctx, s, m.buildReport(ctx, m.now().In(m.zone.location()), false))
}

// zoneCache is the server's time zone as /etc/localtime says now. Go reads
// that file once, when the panel starts; the daily report reads it again
// (only when it changed), so a time zone set on the System page, which
// replaces /etc/localtime through timedatectl, applies to the next report
// without a restart. A nil zoneCache is the panel's start-up zone.
type zoneCache struct {
	path string

	mu  sync.Mutex
	key string // the file's link target, size and time when loc was read
	loc *time.Location
}

func (z *zoneCache) location() *time.Location {
	if z == nil {
		return time.Local
	}
	// A TZ variable set for the panel wins over the file, as it does for Go.
	if _, set := os.LookupEnv("TZ"); set {
		return time.Local
	}
	fi, err := os.Stat(z.path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > 1<<20 {
		return time.Local
	}
	link, _ := os.Readlink(z.path)
	key := fmt.Sprintf("%s|%d|%d", link, fi.Size(), fi.ModTime().UnixNano())
	z.mu.Lock()
	defer z.mu.Unlock()
	if z.loc != nil && key == z.key {
		return z.loc
	}
	data, err := os.ReadFile(z.path)
	if err != nil {
		return time.Local
	}
	name := "Local"
	if i := strings.LastIndex(link, "zoneinfo/"); i >= 0 {
		name = link[i+len("zoneinfo/"):]
	}
	loc, err := time.LoadLocationFromTZData(name, data)
	if err != nil {
		return time.Local
	}
	z.key, z.loc = key, loc
	return loc
}

func (m *Monitor) sendReport(ctx context.Context, s Settings, d ReportData) map[string]TestResult {
	host := hostname()
	return m.deliver(ctx, s, message{kind: "report", subject: "Daily report: " + host,
		text: renderReport(d, reportLimit-utf16Len("["+host+"] ")), channels: s.ReportChannels})
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// renderReport writes the report as plain text of at most limit UTF-16
// code units: with up to 5 names in each list, then fewer until it fits.
func renderReport(d ReportData, limit int) string {
	var text string
	for _, n := range []int{5, 3, 1, 0} {
		if text = renderWith(d, n); utf16Len(text) <= limit {
			return text
		}
	}
	return truncateUTF16(text, limit)
}

// names lists at most n items, then "and N more"; with n = 0, only how
// many there are.
func names[T any](items []T, n int, f func(T) string) string {
	if n == 0 {
		return fmt.Sprint(len(items))
	}
	var parts []string
	for i, it := range items {
		if i == n {
			break
		}
		parts = append(parts, f(it))
	}
	s := strings.Join(parts, ", ")
	if more := len(items) - len(parts); more > 0 {
		if s != "" {
			s += " "
		}
		s += fmt.Sprintf("and %d more", more)
	}
	return s
}

// item is one name of a list, one line of printable characters, not too
// long: the names come from websites, sign-ins and registries.
func item(s string) string { return oneLine(s, 64) }

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func daysText(days int) string {
	if days <= 0 {
		return "ended"
	}
	return plural(days, "day", "days")
}

// renderWith writes the report with at most n names in each list.
func renderWith(d ReportData, n int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "📊 Daily report, %s to %s", d.Since.Format("Jan 2 15:04"), d.Until.Format("Jan 2 15:04"))

	var srv []string
	if d.Health {
		srv = append(srv, fmt.Sprintf("CPU %.0f%% on average, %.0f%% at most", d.CPUAvg, d.CPUMax),
			fmt.Sprintf("memory %.0f%%, %.0f%% at most", d.MemAvg, d.MemMax))
	}
	if d.DiskFree > 0 || d.DiskPct > 0 {
		srv = append(srv, fmt.Sprintf("disk %.0f%% full, %s free", d.DiskPct, bytesText(d.DiskFree)))
	}
	if d.SwapTotal > 0 {
		srv = append(srv, fmt.Sprintf("swap %s of %s used", bytesText(d.SwapUsed), bytesText(d.SwapTotal)))
	}
	if len(srv) > 0 {
		b.WriteString("\nServer: " + strings.Join(srv, "; ") + ".")
	}

	if d.Monitored > 0 {
		if len(d.Sites) == 0 {
			fmt.Fprintf(&b, "\nWebsites: the %s stayed up.", plural(d.Monitored, "monitored website", "monitored websites"))
		} else {
			b.WriteString("\nWebsites with failed checks: " + names(d.Sites, n, func(s SiteFailures) string {
				t := fmt.Sprintf("%s %.1f%% up", item(s.Domain), s.Uptime)
				if s.DownNow {
					t += ", down now"
				}
				return t
			}) + ".")
		}
	}
	if len(d.Certs) > 0 {
		b.WriteString("\nCertificates ending soon: " + names(d.Certs, n, func(e Expiring) string {
			return item(e.Name) + " (" + daysText(e.Days) + ")"
		}) + ".")
	}
	if len(d.Domains) > 0 {
		b.WriteString("\nDomains ending soon: " + names(d.Domains, n, func(e Expiring) string {
			return item(e.Name) + " (" + daysText(e.Days) + ")"
		}) + ".")
	}

	switch {
	case len(d.BackupsFailed) > 0 && n == 0:
		fmt.Fprintf(&b, "\nBackups: %d made, %d failed.", d.Backups, len(d.BackupsFailed))
	case len(d.BackupsFailed) > 0:
		fmt.Fprintf(&b, "\nBackups: %d made, %d failed: %s.", d.Backups, len(d.BackupsFailed), names(d.BackupsFailed, n, item))
	case d.Backups > 0:
		fmt.Fprintf(&b, "\nBackups: %d made.", d.Backups)
	default:
		b.WriteString("\nBackups: none made.")
	}

	logins := func(label string, list []LoginCount, failed int, what string) {
		total := 0
		for _, l := range list {
			total += l.Count
		}
		b.WriteString("\n" + label + ": ")
		if total == 0 {
			b.WriteString("none")
		} else if n == 0 {
			b.WriteString(fmt.Sprint(total))
		} else {
			b.WriteString(fmt.Sprintf("%d (", total) + names(list, n, func(l LoginCount) string {
				t := item(l.User) + " from " + item(l.IP)
				if l.Count > 1 {
					t += fmt.Sprintf(" ×%d", l.Count)
				}
				return t
			}) + ")")
		}
		if failed > 0 {
			b.WriteString("; " + plural(failed, what, what+"s"))
		}
		b.WriteString(".")
	}
	logins("Panel sign-ins", d.PanelLogins, d.PanelFailed, "failed attempt")
	if d.SSHRead {
		logins("SSH sign-ins", d.SSHLogins, d.SSHFailed, "failed attempt")
	}

	if d.SecChecked {
		if d.SecCritical+d.SecWarns == 0 {
			b.WriteString("\nSecurity check: no problem open.")
		} else {
			fmt.Fprintf(&b, "\nSecurity check: %d critical, %s", d.SecCritical, plural(d.SecWarns, "warning", "warnings"))
			if len(d.SecNew) > 0 {
				b.WriteString("; new: " + names(d.SecNew, n, item))
			}
			b.WriteString(".")
		}
	}
	if d.UpdatesChecked {
		switch {
		case d.Updates == 0:
			b.WriteString("\nUpdates: the system is up to date.")
		case d.SecUpdates > 0:
			fmt.Fprintf(&b, "\nUpdates: %s waiting (%d in all).", plural(d.SecUpdates, "security update", "security updates"), d.Updates)
		default:
			fmt.Fprintf(&b, "\nUpdates: %s waiting.", plural(d.Updates, "update", "updates"))
		}
		if d.RebootNeeded {
			b.WriteString(" A restart is needed to finish installing updates.")
		}
	}
	if d.MalwareScans > 0 {
		if len(d.Malware) == 0 {
			fmt.Fprintf(&b, "\nMalware scan: %s scanned, nothing found.", plural(d.MalwareScans, "website", "websites"))
		} else {
			b.WriteString("\nMalware scan: findings in " + names(d.Malware, n, func(c Count) string {
				return fmt.Sprintf("%s (%d)", item(c.Name), c.N)
			}) + ".")
		}
	}
	b.WriteString("\n— " + version.AppName)
	return b.String()
}

// bytesText writes a size with 1024-based units: "812 MB", "21.3 GB".
func bytesText(n uint64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	v, i := float64(n), 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i >= 3 && v < 100 {
		return fmt.Sprintf("%.1f %s", v, units[i])
	}
	return fmt.Sprintf("%.0f %s", v, units[i])
}
