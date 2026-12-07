package backup

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPlanPanelDocker(t *testing.T) {
	st := &PanelState{
		Software: []PanelSoftware{{ID: "docker"}},
		DockerNetworks: []PanelNetwork{
			{Name: "shared", Driver: "bridge", Subnet: "172.30.0.0/24", Gateway: "172.30.0.1", Internal: true},
			{Name: "plain", Driver: "bridge"},
			{Name: "here", Driver: "bridge"},
			{Name: "clash", Driver: "bridge", Subnet: "172.17.5.0/24"},
			{Name: "mac", Driver: "macvlan", Subnet: "192.168.1.0/24", Custom: true},
			{Name: "v6", Driver: "bridge", Custom: true},
			{Name: "bad;name", Driver: "bridge"},
			{Name: "badnet", Driver: "bridge", Subnet: "127.0.0.0/8"},
		},
		DockerRegistries: []PanelRegistry{
			{Host: "ghcr.io", Username: "me", Secret: "ghp_secret_1234"},
			{Host: "docker.io", Username: "you", Secret: "dckr_pat_abcd"},
			{Host: "http://evil.example.com", Username: "x", Secret: "y"},
			{Host: "reg.example.com", Username: "a:b", Secret: "y"},
		},
	}
	env := planEnv(true)
	env.DockerNetworks = map[string][]string{"bridge": {"172.17.0.0/16"}, "here": {}}
	env.DockerRegistries = map[string]bool{"docker.io": true}
	items := PlanPanel(st, env)
	got := map[string]PanelItem{}
	for _, it := range items {
		if it.Group == "docker" {
			got[it.ID] = it
		}
	}
	for id, want := range map[string]string{
		"docker_network:0":  "new  shared subnet 172.30.0.0/24, gateway 172.30.0.1, internal true",
		"docker_network:1":  "new  plain addresses chosen by Docker true",
		"docker_network:2":  "exists  here addresses chosen by Docker false",
		"docker_network:3":  "invalid network_overlap:bridge clash subnet 172.17.5.0/24 false",
		"docker_network:4":  "manual network_custom mac driver macvlan, subnet 192.168.1.0/24 false",
		"docker_network:5":  "manual network_custom v6 addresses chosen by Docker false",
		"docker_network:6":  "invalid invalid_value bad;name addresses chosen by Docker false",
		"docker_network:7":  "invalid invalid_value badnet subnet 127.0.0.0/8 false",
		"docker_registry:0": "new  ghcr.io user me, password ••••1234 true",
		"docker_registry:1": "exists  docker.io user you, password ••••abcd false",
		"docker_registry:2": "invalid invalid_value http://evil.example.com user x, password •••• false",
		"docker_registry:3": "invalid invalid_value reg.example.com user a:b, password •••• false",
	} {
		it, ok := got[id]
		if !ok {
			t.Errorf("%s missing", id)
			continue
		}
		line := it.Status + " " + it.Reason + " " + it.Title + " " + it.Detail + " " + map[bool]string{true: "true", false: "false"}[it.Default]
		if line != want {
			t.Errorf("%s: %q\n want %q", id, line, want)
		}
		if strings.Contains(it.Detail, "secret") || strings.Contains(it.Detail, "ghp_") {
			t.Errorf("%s shows the secret: %s", id, it.Detail)
		}
	}
	// The docker group comes after the panel's services and before the
	// schedules, so Docker is installed (software) before networks.
	order := []string{}
	for _, it := range items {
		if len(order) == 0 || order[len(order)-1] != it.Group {
			order = append(order, it.Group)
		}
	}
	if strings.Join(order, ",") != "software,docker" {
		t.Errorf("groups: %v", order)
	}

	// Without Docker here or in the backup, networks are not available;
	// registries still are.
	st.Software = nil
	env.Software = map[string]bool{}
	for _, it := range PlanPanel(st, env) {
		if it.ID == "docker_network:0" && (it.Status != ItemUnavailable || it.Reason != "docker_needed") {
			t.Errorf("without Docker: %+v", it)
		}
		if it.ID == "docker_registry:0" && it.Status != ItemNew {
			t.Errorf("registry without Docker: %+v", it)
		}
	}

	// The backup's JSON keeps them; an older backup has none.
	b, _ := json.Marshal(st)
	var back PanelState
	if err := json.Unmarshal(b, &back); err != nil || len(back.DockerNetworks) != 8 || back.DockerRegistries[0].Secret != "ghp_secret_1234" {
		t.Errorf("round trip: %+v %v", back, err)
	}
	var old PanelState
	json.Unmarshal([]byte(`{"format":1,"server":"x","sites":[]}`), &old)
	for _, it := range PlanPanel(&old, env) {
		if it.Group == "docker" {
			t.Errorf("an older backup plans %+v", it)
		}
	}
}
