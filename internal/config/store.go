package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ProxySummary represents a parsed [[proxies]] entry for UI overview display.
type ProxySummary struct {
	Name          string   `json:"name"`
	Type          string   `json:"type"`
	LocalIP       string   `json:"localIP"`
	LocalPort     string   `json:"localPort"`
	RemotePort    string   `json:"remotePort"`
	CustomDomains []string `json:"customDomains"`
	Subdomain     string   `json:"subdomain"`
	Plugin        string   `json:"plugin"`
}

// TOMLSummary holds lightweight metadata parsed from an frpc TOML file.
type TOMLSummary struct {
	ServerAddr string         `json:"serverAddr"`
	ServerPort string         `json:"serverPort"`
	Protocol   string         `json:"protocol"`
	Proxies    []ProxySummary `json:"proxies"`
}

// ProfileMeta stores persistent metadata for a single frpc TOML configuration.
type ProfileMeta struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	AutoStart bool      `json:"autoStart"`
	Order     int       `json:"order"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Profile combines metadata, raw TOML content, and parsed summary.
type Profile struct {
	ProfileMeta
	Content string      `json:"content"`
	Summary TOMLSummary `json:"summary"`
}

// Options stores global manager settings.
type Options struct {
	AutoRestart    bool `json:"autoRestart"`
	RestartDelayMs int  `json:"restartDelayMs"`
	MaxLogLines    int  `json:"maxLogLines"`
}

type stateFile struct {
	Profiles []ProfileMeta `json:"profiles"`
	Options  Options       `json:"options"`
}

// Store manages TOML config files and state.json in the data directory.
type Store struct {
	mu      sync.RWMutex
	dataDir string
	state   stateFile
}

const defaultExampleTOML = `# frpc TOML 配置示例
# 修改为你的 frps 服务器信息后，点击「保存」并「启动」即可生效
# 左侧可添加任意多个云端配置，互不干扰，支持同时运行

serverAddr = "127.0.0.1"
serverPort = 7000

[auth]
method = "token"
token = "your-secret-token"

[transport]
protocol = "tcp"
# tls.enable = true

[[proxies]]
name = "dsm-web"
type = "tcp"
localIP = "127.0.0.1"
localPort = 5000
remotePort = 15000

# [[proxies]]
# name = "nas-ssh"
# type = "tcp"
# localIP = "127.0.0.1"
# localPort = 22
# remotePort = 10022
`

func NewStore(dataDir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dataDir, "configs"), 0o755); err != nil {
		return nil, fmt.Errorf("create configs dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "logs"), 0o755); err != nil {
		return nil, fmt.Errorf("create logs dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "bin"), 0o755); err != nil {
		return nil, fmt.Errorf("create bin dir: %w", err)
	}

	s := &Store{
		dataDir: dataDir,
		state: stateFile{
			Options: Options{
				AutoRestart:    true,
				RestartDelayMs: 5000,
				MaxLogLines:    500,
			},
		},
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) DataDir() string {
	return s.dataDir
}

func (s *Store) ConfigPath(id string) string {
	return filepath.Join(s.dataDir, "configs", sanitizeID(id)+".toml")
}

func (s *Store) LogPath(id string) string {
	return filepath.Join(s.dataDir, "logs", sanitizeID(id)+".log")
}

func (s *Store) CustomFrpcPath() string {
	return filepath.Join(s.dataDir, "bin", "frpc")
}

func (s *Store) statePath() string {
	return filepath.Join(s.dataDir, "state.json")
}

func (s *Store) load() error {
	data, err := os.ReadFile(s.statePath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// Discover any orphan .toml files in configs/ or seed example
			if err := s.syncOrSeed(); err != nil {
				return err
			}
			return s.saveLocked()
		}
		return fmt.Errorf("read state.json: %w", err)
	}
	if err := json.Unmarshal(data, &s.state); err != nil {
		return fmt.Errorf("parse state.json: %w", err)
	}
	if s.state.Options.RestartDelayMs <= 0 {
		s.state.Options.RestartDelayMs = 5000
	}
	if s.state.Options.MaxLogLines <= 0 {
		s.state.Options.MaxLogLines = 500
	}
	return nil
}

func (s *Store) syncOrSeed() error {
	entries, err := os.ReadDir(filepath.Join(s.dataDir, "configs"))
	if err != nil {
		return err
	}
	now := time.Now()
	order := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".toml") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".toml")
		s.state.Profiles = append(s.state.Profiles, ProfileMeta{
			ID:        id,
			Name:      id,
			AutoStart: false,
			Order:     order,
			CreatedAt: now,
			UpdatedAt: now,
		})
		order++
	}
	if len(s.state.Profiles) == 0 {
		id := "example"
		if err := os.WriteFile(s.ConfigPath(id), []byte(defaultExampleTOML), 0o644); err != nil {
			return err
		}
		s.state.Profiles = append(s.state.Profiles, ProfileMeta{
			ID:        id,
			Name:      "示例云端节点",
			AutoStart: false,
			Order:     0,
			CreatedAt: now,
			UpdatedAt: now,
		})
	}
	return nil
}

func (s *Store) saveLocked() error {
	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.statePath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.statePath())
}

func (s *Store) List() ([]Profile, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	metas := make([]ProfileMeta, len(s.state.Profiles))
	copy(metas, s.state.Profiles)
	sort.Slice(metas, func(i, j int) bool {
		if metas[i].Order != metas[j].Order {
			return metas[i].Order < metas[j].Order
		}
		return metas[i].CreatedAt.Before(metas[j].CreatedAt)
	})

	result := make([]Profile, 0, len(metas))
	for _, meta := range metas {
		raw, err := os.ReadFile(s.ConfigPath(meta.ID))
		content := ""
		if err == nil {
			content = string(raw)
		}
		result = append(result, Profile{
			ProfileMeta: meta,
			Content:     content,
			Summary:     ParseTOMLSummary(content),
		})
	}
	return result, nil
}

func (s *Store) Get(id string) (*Profile, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, meta := range s.state.Profiles {
		if meta.ID == id {
			raw, err := os.ReadFile(s.ConfigPath(meta.ID))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
			content := string(raw)
			return &Profile{
				ProfileMeta: meta,
				Content:     content,
				Summary:     ParseTOMLSummary(content),
			}, nil
		}
	}
	return nil, os.ErrNotExist
}

func (s *Store) Create(name, content string, autoStart bool) (*Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("配置名称不能为空")
	}
	if strings.TrimSpace(content) == "" {
		content = defaultExampleTOML
	}

	id := newID()
	now := time.Now()
	maxOrder := -1
	for _, p := range s.state.Profiles {
		if p.Order > maxOrder {
			maxOrder = p.Order
		}
	}

	if err := os.WriteFile(s.ConfigPath(id), []byte(content), 0o644); err != nil {
		return nil, err
	}

	meta := ProfileMeta{
		ID:        id,
		Name:      name,
		AutoStart: autoStart,
		Order:     maxOrder + 1,
		CreatedAt: now,
		UpdatedAt: now,
	}
	s.state.Profiles = append(s.state.Profiles, meta)
	if err := s.saveLocked(); err != nil {
		return nil, err
	}

	return &Profile{
		ProfileMeta: meta,
		Content:     content,
		Summary:     ParseTOMLSummary(content),
	}, nil
}

func (s *Store) Update(id string, name *string, content *string, autoStart *bool) (*Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	idx := -1
	for i, p := range s.state.Profiles {
		if p.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, os.ErrNotExist
	}

	if name != nil {
		trimmed := strings.TrimSpace(*name)
		if trimmed == "" {
			return nil, errors.New("配置名称不能为空")
		}
		s.state.Profiles[idx].Name = trimmed
	}
	if autoStart != nil {
		s.state.Profiles[idx].AutoStart = *autoStart
	}

	var finalContent string
	if content != nil {
		finalContent = *content
		if err := os.WriteFile(s.ConfigPath(id), []byte(finalContent), 0o644); err != nil {
			return nil, err
		}
	} else {
		raw, _ := os.ReadFile(s.ConfigPath(id))
		finalContent = string(raw)
	}

	s.state.Profiles[idx].UpdatedAt = time.Now()
	if err := s.saveLocked(); err != nil {
		return nil, err
	}

	meta := s.state.Profiles[idx]
	return &Profile{
		ProfileMeta: meta,
		Content:     finalContent,
		Summary:     ParseTOMLSummary(finalContent),
	}, nil
}

func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	idx := -1
	for i, p := range s.state.Profiles {
		if p.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return os.ErrNotExist
	}

	s.state.Profiles = append(s.state.Profiles[:idx], s.state.Profiles[idx+1:]...)
	_ = os.Remove(s.ConfigPath(id))
	_ = os.Remove(s.LogPath(id))
	return s.saveLocked()
}

func (s *Store) GetOptions() Options {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state.Options
}

func (s *Store) UpdateOptions(opts Options) (Options, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if opts.RestartDelayMs < 1000 {
		opts.RestartDelayMs = 1000
	}
	if opts.MaxLogLines < 100 {
		opts.MaxLogLines = 100
	}
	if opts.MaxLogLines > 5000 {
		opts.MaxLogLines = 5000
	}
	s.state.Options = opts
	if err := s.saveLocked(); err != nil {
		return Options{}, err
	}
	return s.state.Options, nil
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func sanitizeID(id string) string {
	var sb strings.Builder
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			sb.WriteRune(r)
		}
	}
	if sb.Len() == 0 {
		return "unknown"
	}
	return sb.String()
}

// ParseTOMLSummary extracts common frpc fields for display in the UI.
// It is intentionally forgiving so any valid TOML (including future frp fields) works seamlessly.
func ParseTOMLSummary(content string) TOMLSummary {
	summary := TOMLSummary{
		Protocol: "tcp",
		Proxies:  []ProxySummary{},
	}

	section := ""
	var currentProxy *ProxySummary

	flushProxy := func() {
		if currentProxy != nil {
			summary.Proxies = append(summary.Proxies, *currentProxy)
			currentProxy = nil
		}
	}

	lines := strings.Split(content, "\n")
	for _, rawLine := range lines {
		line := stripTOMLComment(rawLine)
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		// Array of tables: [[proxies]]
		if strings.HasPrefix(line, "[[") && strings.HasSuffix(line, "]]") {
			flushProxy()
			section = strings.TrimSpace(line[2 : len(line)-2])
			if section == "proxies" {
				currentProxy = &ProxySummary{
					Type:    "tcp",
					LocalIP: "127.0.0.1",
				}
			}
			continue
		}

		// Table header: [transport], [proxies.plugin], or INI [common] / [proxy_name]
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			newSection := strings.TrimSpace(line[1 : len(line)-1])
			if !strings.HasPrefix(newSection, "proxies.") {
				flushProxy()
			}
			section = newSection
			if !isKnownNonProxySection(newSection) {
				currentProxy = &ProxySummary{
					Name:    newSection,
					Type:    "tcp",
					LocalIP: "127.0.0.1",
				}
			}
			continue
		}

		eqIdx := strings.IndexByte(line, '=')
		if eqIdx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:eqIdx])
		val := strings.TrimSpace(line[eqIdx+1:])

		switch {
		case section == "" || section == "common":
			switch key {
			case "serverAddr", "server_addr":
				summary.ServerAddr = unquoteTOML(val)
			case "serverPort", "server_port":
				summary.ServerPort = unquoteTOML(val)
			case "transport.protocol", "protocol":
				summary.Protocol = unquoteTOML(val)
			}
		case section == "transport":
			if key == "protocol" {
				summary.Protocol = unquoteTOML(val)
			}
		case (section == "proxies" || !isKnownNonProxySection(section)) && currentProxy != nil:
			switch key {
			case "name":
				currentProxy.Name = unquoteTOML(val)
			case "type":
				currentProxy.Type = unquoteTOML(val)
			case "localIP", "local_ip":
				currentProxy.LocalIP = unquoteTOML(val)
			case "localPort", "local_port":
				currentProxy.LocalPort = unquoteTOML(val)
			case "remotePort", "remote_port":
				currentProxy.RemotePort = unquoteTOML(val)
			case "subdomain":
				currentProxy.Subdomain = unquoteTOML(val)
			case "customDomains", "custom_domains":
				currentProxy.CustomDomains = parseTOMLStringArray(val)
			case "plugin", "plugin.type":
				currentProxy.Plugin = unquoteTOML(val)
			}
		case section == "proxies.plugin" && currentProxy != nil:
			if key == "type" {
				currentProxy.Plugin = unquoteTOML(val)
			}
		}
	}
	flushProxy()
	return summary
}

func isKnownNonProxySection(section string) bool {
	switch section {
	case "common", "transport", "auth", "log", "webServer", "featureGates", "natHoleAnalysisDataReserveHours":
		return true
	}
	for _, prefix := range []string{"transport.", "auth.", "log.", "webServer.", "proxies.", "visitors."} {
		if strings.HasPrefix(section, prefix) {
			return true
		}
	}
	return false
}

func stripTOMLComment(line string) string {
	inSingle := false
	inDouble := false
	escaped := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' && inDouble {
			escaped = true
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
		} else if c == '\'' && !inDouble {
			inSingle = !inSingle
		} else if c == '#' && !inSingle && !inDouble {
			return line[:i]
		}
	}
	return line
}

func unquoteTOML(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		if u, err := strconv.Unquote(s); err == nil {
			return u
		}
		return s[1 : len(s)-1]
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return s[1 : len(s)-1]
	}
	return s
}

func parseTOMLStringArray(s string) []string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "[") || !strings.HasSuffix(s, "]") {
		if s != "" {
			return []string{unquoteTOML(s)}
		}
		return nil
	}
	inner := strings.TrimSpace(s[1 : len(s)-1])
	if inner == "" {
		return nil
	}
	parts := strings.Split(inner, ",")
	var out []string
	for _, p := range parts {
		v := unquoteTOML(p)
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}
