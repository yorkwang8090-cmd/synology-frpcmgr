package web

import (
	"embed"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"synology-frpcmgr/internal/config"
	"synology-frpcmgr/internal/manager"
)

//go:embed static/*
var staticFS embed.FS

type Server struct {
	store      *config.Store
	mgr        *manager.Manager
	appVersion string
	mux        *http.ServeMux
}

type ProfileView struct {
	config.Profile
	Status manager.Status `json:"status"`
}

func NewServer(store *config.Store, mgr *manager.Manager, appVersion string) *Server {
	s := &Server{
		store:      store,
		mgr:        mgr,
		appVersion: appVersion,
		mux:        http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /api/info", s.handleInfo)
	s.mux.HandleFunc("GET /api/profiles", s.handleListProfiles)
	s.mux.HandleFunc("POST /api/profiles", s.handleCreateProfile)
	s.mux.HandleFunc("PUT /api/profiles/{id}", s.handleUpdateProfile)
	s.mux.HandleFunc("DELETE /api/profiles/{id}", s.handleDeleteProfile)
	s.mux.HandleFunc("POST /api/profiles/{id}/start", s.handleStartProfile)
	s.mux.HandleFunc("POST /api/profiles/{id}/stop", s.handleStopProfile)
	s.mux.HandleFunc("POST /api/profiles/{id}/restart", s.handleRestartProfile)
	s.mux.HandleFunc("GET /api/profiles/{id}/logs", s.handleGetLogs)
	s.mux.HandleFunc("DELETE /api/profiles/{id}/logs", s.handleClearLogs)
	s.mux.HandleFunc("POST /api/verify", s.handleVerify)
	s.mux.HandleFunc("POST /api/batch/start-all", s.handleStartAll)
	s.mux.HandleFunc("POST /api/batch/stop-all", s.handleStopAll)
	s.mux.HandleFunc("GET /api/options", s.handleGetOptions)
	s.mux.HandleFunc("PUT /api/options", s.handleUpdateOptions)
	s.mux.HandleFunc("POST /api/frpc/upload", s.handleUploadFrpc)
	s.mux.HandleFunc("DELETE /api/frpc/custom", s.handleResetFrpc)

	sub, _ := fs.Sub(staticFS, "static")
	s.mux.Handle("/", http.FileServer(http.FS(sub)))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	frpcVer, binPath, isCustom, err := s.mgr.FrpcVersion()
	verErr := ""
	if err != nil {
		verErr = err.Error()
	}
	hostname, _ := os.Hostname()
	writeJSON(w, http.StatusOK, map[string]any{
		"appVersion":  s.appVersion,
		"frpcVersion": frpcVer,
		"frpcError":   verErr,
		"frpcBin":     binPath,
		"isCustomBin": isCustom,
		"dataDir":     s.store.DataDir(),
		"hostname":    hostname,
		"arch":        runtime.GOARCH,
		"os":          runtime.GOOS,
	})
}

func (s *Server) handleListProfiles(w http.ResponseWriter, r *http.Request) {
	profiles, err := s.store.List()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]ProfileView, 0, len(profiles))
	for _, p := range profiles {
		out = append(out, ProfileView{
			Profile: p,
			Status:  s.mgr.Status(p.ID),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateProfile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name      string `json:"name"`
		Content   string `json:"content"`
		AutoStart bool   `json:"autoStart"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "无效的 JSON 请求")
		return
	}
	p, err := s.store.Create(req.Name, req.Content, req.AutoStart)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, ProfileView{
		Profile: *p,
		Status:  s.mgr.Status(p.ID),
	})
}

func (s *Server) handleUpdateProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Name      *string `json:"name"`
		Content   *string `json:"content"`
		AutoStart *bool   `json:"autoStart"`
		Restart   bool    `json:"restart"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "无效的 JSON 请求")
		return
	}
	p, err := s.store.Update(id, req.Name, req.Content, req.AutoStart)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Restart {
		if err := s.mgr.Restart(id); err != nil {
			writeErr(w, http.StatusInternalServerError, "配置已保存，但重启失败: "+err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, ProfileView{
		Profile: *p,
		Status:  s.mgr.Status(p.ID),
	})
}

func (s *Server) handleDeleteProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.mgr.Delete(id); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleStartProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.mgr.Start(id); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.mgr.Status(id))
}

func (s *Server) handleStopProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.mgr.Stop(id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.mgr.Status(id))
}

func (s *Server) handleRestartProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.mgr.Restart(id); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.mgr.Status(id))
}

func (s *Server) handleGetLogs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	writeJSON(w, http.StatusOK, map[string]any{
		"id":    id,
		"lines": s.mgr.GetLogs(id),
	})
}

func (s *Server) handleClearLogs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.mgr.ClearLogs(id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleVerify(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "无效的 JSON 请求")
		return
	}
	out, err := s.mgr.VerifyTOML(req.Content)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     false,
			"output": out,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"output": out,
	})
}

func (s *Server) handleStartAll(w http.ResponseWriter, r *http.Request) {
	s.mgr.StartAll()
	writeJSON(w, http.StatusOK, s.mgr.AllStatuses())
}

func (s *Server) handleStopAll(w http.ResponseWriter, r *http.Request) {
	s.mgr.StopAll()
	writeJSON(w, http.StatusOK, s.mgr.AllStatuses())
}

func (s *Server) handleGetOptions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.GetOptions())
}

func (s *Server) handleUpdateOptions(w http.ResponseWriter, r *http.Request) {
	var opts config.Options
	if err := json.NewDecoder(r.Body).Decode(&opts); err != nil {
		writeErr(w, http.StatusBadRequest, "无效的 JSON 请求")
		return
	}
	updated, err := s.store.UpdateOptions(opts)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleUploadFrpc(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "解析上传文件失败: "+err.Error())
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "缺少 file 字段")
		return
	}
	defer file.Close()

	dst := s.store.CustomFrpcPath()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "无法写入文件: "+err.Error())
		return
	}
	if _, err := io.Copy(out, file); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		writeErr(w, http.StatusInternalServerError, "写入失败: "+err.Error())
		return
	}
	out.Close()

	// Verify the uploaded binary is actually a runnable frpc for this architecture
	verOut, err := exec.Command(tmp, "-v").CombinedOutput()
	if err != nil {
		_ = os.Remove(tmp)
		writeErr(w, http.StatusBadRequest, "上传的二进制无法运行（请确认架构匹配 "+runtime.GOARCH+"）: "+strings.TrimSpace(string(verOut)))
		return
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		writeErr(w, http.StatusInternalServerError, "保存失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"version": strings.TrimSpace(string(verOut)),
	})
}

func (s *Server) handleResetFrpc(w http.ResponseWriter, r *http.Request) {
	_ = os.Remove(s.store.CustomFrpcPath())
	ver, binPath, isCustom, _ := s.mgr.FrpcVersion()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"frpcVersion": ver,
		"frpcBin":     binPath,
		"isCustomBin": isCustom,
	})
}
