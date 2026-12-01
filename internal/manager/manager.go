package manager

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"synology-frpcmgr/internal/config"
)

type State string

const (
	StateStopped    State = "stopped"
	StateRunning    State = "running"
	StateRestarting State = "restarting"
	StateError      State = "error"
)

type Status struct {
	ID           string    `json:"id"`
	State        State     `json:"state"`
	PID          int       `json:"pid"`
	StartedAt    time.Time `json:"startedAt,omitempty"`
	UptimeSec    int64     `json:"uptimeSec"`
	LastError    string    `json:"lastError,omitempty"`
	RestartCount int       `json:"restartCount"`
}

type instance struct {
	mu           sync.Mutex
	id           string
	state        State
	cmd          *exec.Cmd
	cancel       context.CancelFunc
	stopReq      bool
	pid          int
	startedAt    time.Time
	lastError    string
	restartCount int
	logLines     []string
}

type Manager struct {
	mu          sync.RWMutex
	store       *config.Store
	bundledFrpc string
	instances   map[string]*instance
	shuttingDn  bool
}

func New(store *config.Store, bundledFrpc string) *Manager {
	return &Manager{
		store:       store,
		bundledFrpc: bundledFrpc,
		instances:   make(map[string]*instance),
	}
}

// ActiveFrpcBin returns the custom uploaded frpc binary if present and executable,
// otherwise falls back to the bundled frpc binary.
func (m *Manager) ActiveFrpcBin() (path string, isCustom bool) {
	custom := m.store.CustomFrpcPath()
	if info, err := os.Stat(custom); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
		return custom, true
	}
	return m.bundledFrpc, false
}

// FrpcVersion returns the output of `frpc -v`.
func (m *Manager) FrpcVersion() (version string, binPath string, isCustom bool, err error) {
	binPath, isCustom = m.ActiveFrpcBin()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, runErr := exec.CommandContext(ctx, binPath, "-v").CombinedOutput()
	if runErr != nil {
		return "", binPath, isCustom, fmt.Errorf("执行 frpc -v 失败: %v (%s)", runErr, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), binPath, isCustom, nil
}

// VerifyTOML runs `frpc verify -c <tmp.toml>` to validate configuration syntax.
func (m *Manager) VerifyTOML(content string) (string, error) {
	binPath, _ := m.ActiveFrpcBin()
	tmpFile, err := os.CreateTemp("", "frpcmgr-verify-*.toml")
	if err != nil {
		return "", err
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	if _, err := tmpFile.WriteString(content); err != nil {
		tmpFile.Close()
		return "", err
	}
	tmpFile.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, runErr := exec.CommandContext(ctx, binPath, "verify", "-c", tmpPath).CombinedOutput()
	output := strings.TrimSpace(string(out))
	if runErr != nil {
		if output == "" {
			output = runErr.Error()
		}
		return output, errors.New(output)
	}
	if output == "" {
		output = "configuration syntax is ok"
	}
	return output, nil
}

func (m *Manager) getOrCreateInstance(id string) *instance {
	m.mu.Lock()
	defer m.mu.Unlock()
	inst, ok := m.instances[id]
	if !ok {
		inst = &instance{
			id:    id,
			state: StateStopped,
		}
		m.instances[id] = inst
	}
	return inst
}

func (m *Manager) Start(id string) error {
	if _, err := m.store.Get(id); err != nil {
		return fmt.Errorf("配置不存在: %w", err)
	}
	binPath, _ := m.ActiveFrpcBin()
	if _, err := os.Stat(binPath); err != nil {
		return fmt.Errorf("找不到 frpc 可执行文件 (%s): %w", binPath, err)
	}

	inst := m.getOrCreateInstance(id)
	inst.mu.Lock()
	if inst.state == StateRunning || inst.state == StateRestarting {
		inst.mu.Unlock()
		return nil
	}
	inst.stopReq = false
	inst.lastError = ""
	inst.restartCount = 0
	ctx, cancel := context.WithCancel(context.Background())
	inst.cancel = cancel
	inst.mu.Unlock()

	return m.launchProcess(inst, ctx)
}

func (m *Manager) launchProcess(inst *instance, ctx context.Context) error {
	binPath, _ := m.ActiveFrpcBin()
	cfgPath := m.store.ConfigPath(inst.id)

	cmd := exec.Command(binPath, "-c", cfgPath)
	// Put child in its own process group so stopping is clean.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}

	if err := cmd.Start(); err != nil {
		inst.mu.Lock()
		inst.state = StateError
		inst.lastError = err.Error()
		inst.pid = 0
		inst.mu.Unlock()
		m.appendLog(inst, fmt.Sprintf("[frpcmgr] 启动失败: %v", err))
		return err
	}

	inst.mu.Lock()
	inst.cmd = cmd
	inst.pid = cmd.Process.Pid
	inst.state = StateRunning
	inst.startedAt = time.Now()
	inst.lastError = ""
	inst.mu.Unlock()

	m.appendLog(inst, fmt.Sprintf("[frpcmgr] 已启动 frpc (PID=%d, 配置=%s)", cmd.Process.Pid, cfgPath))

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		m.streamOutput(inst, stdout)
	}()
	go func() {
		defer wg.Done()
		m.streamOutput(inst, stderr)
	}()

	go func() {
		wg.Wait()
		waitErr := cmd.Wait()

		inst.mu.Lock()
		stoppedByUser := inst.stopReq
		inst.cmd = nil
		inst.pid = 0
		m.mu.RLock()
		shuttingDown := m.shuttingDn
		m.mu.RUnlock()

		if stoppedByUser || shuttingDown || ctx.Err() != nil {
			inst.state = StateStopped
			inst.mu.Unlock()
			m.appendLog(inst, "[frpcmgr] 进程已停止")
			return
		}

		errMsg := "进程意外退出"
		if waitErr != nil {
			errMsg = fmt.Sprintf("进程异常退出: %v", waitErr)
		}
		inst.lastError = errMsg
		opts := m.store.GetOptions()

		if !opts.AutoRestart {
			inst.state = StateError
			inst.mu.Unlock()
			m.appendLog(inst, "[frpcmgr] "+errMsg)
			return
		}

		inst.restartCount++
		delay := time.Duration(opts.RestartDelayMs) * time.Millisecond
		// Exponential-ish cap for repeated crashes (max 60s)
		if inst.restartCount > 3 {
			factor := inst.restartCount - 2
			if factor > 12 {
				factor = 12
			}
			delay = time.Duration(factor) * 5 * time.Second
		}
		inst.state = StateRestarting
		inst.mu.Unlock()

		m.appendLog(inst, fmt.Sprintf("[frpcmgr] %s，将在 %v 后第 %d 次自动重启...", errMsg, delay, inst.restartCount))

		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			inst.mu.Lock()
			inst.state = StateStopped
			inst.mu.Unlock()
			return
		case <-timer.C:
			inst.mu.Lock()
			if inst.stopReq {
				inst.state = StateStopped
				inst.mu.Unlock()
				return
			}
			inst.mu.Unlock()
			_ = m.launchProcess(inst, ctx)
		}
	}()

	return nil
}

func (m *Manager) Stop(id string) error {
	m.mu.RLock()
	inst, ok := m.instances[id]
	m.mu.RUnlock()
	if !ok {
		return nil
	}

	inst.mu.Lock()
	inst.stopReq = true
	if inst.cancel != nil {
		inst.cancel()
		inst.cancel = nil
	}
	cmd := inst.cmd
	pid := inst.pid
	if cmd == nil || pid == 0 {
		inst.state = StateStopped
		inst.mu.Unlock()
		return nil
	}
	inst.mu.Unlock()

	// Send SIGTERM to process group
	_ = syscall.Kill(-pid, syscall.SIGTERM)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		inst.mu.Lock()
		done := inst.cmd == nil
		inst.mu.Unlock()
		if done {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}

	// Force kill if still alive
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	inst.mu.Lock()
	inst.state = StateStopped
	inst.pid = 0
	inst.cmd = nil
	inst.mu.Unlock()
	return nil
}

func (m *Manager) Restart(id string) error {
	if err := m.Stop(id); err != nil {
		return err
	}
	time.Sleep(200 * time.Millisecond)
	return m.Start(id)
}

func (m *Manager) Delete(id string) error {
	_ = m.Stop(id)
	m.mu.Lock()
	delete(m.instances, id)
	m.mu.Unlock()
	return m.store.Delete(id)
}

func (m *Manager) StartAutoEnabled() {
	profiles, err := m.store.List()
	if err != nil {
		return
	}
	for _, p := range profiles {
		if p.AutoStart {
			_ = m.Start(p.ID)
		}
	}
}

func (m *Manager) StartAll() {
	profiles, err := m.store.List()
	if err != nil {
		return
	}
	for _, p := range profiles {
		_ = m.Start(p.ID)
	}
}

func (m *Manager) StopAll() {
	m.mu.RLock()
	ids := make([]string, 0, len(m.instances))
	for id := range m.instances {
		ids = append(ids, id)
	}
	m.mu.RUnlock()

	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(target string) {
			defer wg.Done()
			_ = m.Stop(target)
		}(id)
	}
	wg.Wait()
}

func (m *Manager) Shutdown() {
	m.mu.Lock()
	m.shuttingDn = true
	m.mu.Unlock()
	m.StopAll()
}

func (m *Manager) Status(id string) Status {
	m.mu.RLock()
	inst, ok := m.instances[id]
	m.mu.RUnlock()
	if !ok {
		return Status{ID: id, State: StateStopped}
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	st := Status{
		ID:           id,
		State:        inst.state,
		PID:          inst.pid,
		StartedAt:    inst.startedAt,
		LastError:    inst.lastError,
		RestartCount: inst.restartCount,
	}
	if inst.state == StateRunning && !inst.startedAt.IsZero() {
		st.UptimeSec = int64(time.Since(inst.startedAt).Seconds())
	}
	return st
}

func (m *Manager) AllStatuses() map[string]Status {
	profiles, _ := m.store.List()
	out := make(map[string]Status, len(profiles))
	for _, p := range profiles {
		out[p.ID] = m.Status(p.ID)
	}
	return out
}

func (m *Manager) streamOutput(inst *instance, r io.Reader) {
	scanner := bufio.NewScanner(r)
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 512*1024)
	for scanner.Scan() {
		line := scanner.Text()
		m.appendLog(inst, line)
	}
}

func (m *Manager) appendLog(inst *instance, line string) {
	maxLines := m.store.GetOptions().MaxLogLines
	if maxLines <= 0 {
		maxLines = 500
	}
	tsLine := line
	// Add timestamp prefix for our own [frpcmgr] lines; frpc already timestamps its own output.
	if strings.HasPrefix(line, "[frpcmgr]") {
		tsLine = fmt.Sprintf("%s %s", time.Now().Format("2006-01-02 15:04:05"), line)
	}

	inst.mu.Lock()
	inst.logLines = append(inst.logLines, tsLine)
	if len(inst.logLines) > maxLines {
		inst.logLines = inst.logLines[len(inst.logLines)-maxLines:]
	}
	inst.mu.Unlock()

	logPath := m.store.LogPath(inst.id)
	// Simple log size cap (2 MB)
	if info, err := os.Stat(logPath); err == nil && info.Size() > 2*1024*1024 {
		_ = os.WriteFile(logPath, []byte(tsLine+"\n"), 0o644)
		return
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err == nil {
		_, _ = f.WriteString(tsLine + "\n")
		_ = f.Close()
	}
}

func (m *Manager) GetLogs(id string) []string {
	m.mu.RLock()
	inst, ok := m.instances[id]
	m.mu.RUnlock()

	if ok {
		inst.mu.Lock()
		if len(inst.logLines) > 0 {
			out := make([]string, len(inst.logLines))
			copy(out, inst.logLines)
			inst.mu.Unlock()
			return out
		}
		inst.mu.Unlock()
	}

	// Fallback to reading persisted log file
	data, err := os.ReadFile(m.store.LogPath(id))
	if err != nil {
		return []string{}
	}
	lines := strings.Split(strings.TrimRight(string(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))), "\n"), "\n")
	maxLines := m.store.GetOptions().MaxLogLines
	if maxLines <= 0 {
		maxLines = 500
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	if len(lines) == 1 && lines[0] == "" {
		return []string{}
	}
	return lines
}

func (m *Manager) ClearLogs(id string) error {
	m.mu.RLock()
	inst, ok := m.instances[id]
	m.mu.RUnlock()
	if ok {
		inst.mu.Lock()
		inst.logLines = nil
		inst.mu.Unlock()
	}
	return os.WriteFile(m.store.LogPath(id), []byte{}, 0o644)
}
