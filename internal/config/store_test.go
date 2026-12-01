package config

import (
	"testing"
)

func TestParseTOMLSummary(t *testing.T) {
	toml := `
# Comment
serverAddr = "42.193.231.166"
serverPort = 7000

[transport]
protocol = "quic"

[[proxies]]
name = "zhusuyun"
type = "tcp"
localIP = "127.0.0.1"
localPort = 80
remotePort = 8093

[[proxies]]
name = "web-dsm"
type = "http"
localIP = "127.0.0.1"
localPort = 5000
customDomains = ["nas.example.com", "dsm.example.com"]
`
	s := ParseTOMLSummary(toml)
	if s.ServerAddr != "42.193.231.166" {
		t.Fatalf("expected serverAddr 42.193.231.166, got %q", s.ServerAddr)
	}
	if s.ServerPort != "7000" {
		t.Fatalf("expected serverPort 7000, got %q", s.ServerPort)
	}
	if s.Protocol != "quic" {
		t.Fatalf("expected protocol quic, got %q", s.Protocol)
	}
	if len(s.Proxies) != 2 {
		t.Fatalf("expected 2 proxies, got %d", len(s.Proxies))
	}
	if s.Proxies[0].Name != "zhusuyun" || s.Proxies[0].RemotePort != "8093" {
		t.Fatalf("unexpected proxy[0]: %+v", s.Proxies[0])
	}
	if s.Proxies[1].Name != "web-dsm" || len(s.Proxies[1].CustomDomains) != 2 {
		t.Fatalf("unexpected proxy[1]: %+v", s.Proxies[1])
	}
}

func TestParseTOMLSummary_INI(t *testing.T) {
	ini := `
[common]
server_addr = 1.2.3.4
server_port = 7000
protocol = tcp

[nas]
type = tcp
local_ip = 127.0.0.1
local_port = 5000
remote_port = 5000

[gitea]
type = tcp
local_ip = 127.0.0.1
local_port = 8418
remote_port = 8418

[mysql]
type = tcp
local_ip = 127.0.0.1
local_port = 33066
remote_port = 33066
`
	s := ParseTOMLSummary(ini)
	if s.ServerAddr != "1.2.3.4" || s.ServerPort != "7000" || s.Protocol != "tcp" {
		t.Fatalf("unexpected common summary: %+v", s)
	}
	if len(s.Proxies) != 3 {
		t.Fatalf("expected 3 proxies, got %d", len(s.Proxies))
	}
	if s.Proxies[0].Name != "nas" || s.Proxies[0].LocalPort != "5000" || s.Proxies[0].RemotePort != "5000" {
		t.Fatalf("unexpected proxy[0]: %+v", s.Proxies[0])
	}
	if s.Proxies[1].Name != "gitea" || s.Proxies[1].LocalPort != "8418" {
		t.Fatalf("unexpected proxy[1]: %+v", s.Proxies[1])
	}
	if s.Proxies[2].Name != "mysql" || s.Proxies[2].RemotePort != "33066" {
		t.Fatalf("unexpected proxy[2]: %+v", s.Proxies[2])
	}
}

func TestStoreCRUD(t *testing.T) {
	dir := t.TempDir()
	st, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	list, err := st.List()
	if err != nil || len(list) != 1 {
		t.Fatalf("expected 1 seeded profile, got %d (err=%v)", len(list), err)
	}

	p1, err := st.Create("node-1", "serverAddr = \"1.1.1.1\"\nserverPort = 7000\n", true)
	if err != nil {
		t.Fatalf("Create p1: %v", err)
	}
	p2, err := st.Create("node-2", "serverAddr = \"2.2.2.2\"\nserverPort = 7001\n", false)
	if err != nil {
		t.Fatalf("Create p2: %v", err)
	}

	list, _ = st.List()
	if len(list) != 3 {
		t.Fatalf("expected 3 profiles, got %d", len(list))
	}

	newName := "node-1-renamed"
	updated, err := st.Update(p1.ID, &newName, nil, nil)
	if err != nil || updated.Name != newName {
		t.Fatalf("Update failed: %v %+v", err, updated)
	}

	if err := st.Delete(p2.ID); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	list, _ = st.List()
	if len(list) != 2 {
		t.Fatalf("expected 2 profiles after delete, got %d", len(list))
	}
}
