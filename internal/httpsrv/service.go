package httpsrv

import (
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Supervisor describes who, if anyone, will restart this process after it
// exits. It changes what the console's Stop button means: unmanaged, Stop is
// final; managed by systemd/launchd, the process comes back on its own.
type Supervisor struct {
	Kind    string `json:"kind"`
	Managed bool   `json:"managed"`
	Note    string `json:"note"`
}

func detectSupervisor() Supervisor {
	switch {
	case os.Getenv("INVOCATION_ID") != "":
		return Supervisor{"systemd", true, "systemd owns this unit: stopping it will be restarted unless the unit is stopped with systemctl."}
	case os.Getenv("XPC_SERVICE_NAME") != "" && !strings.HasPrefix(os.Getenv("XPC_SERVICE_NAME"), "0"):
		return Supervisor{"launchd", true, "launchd owns this job: KeepAlive will bring it back after a stop or crash."}
	case fileExists("/.dockerenv") || os.Getenv("container") != "":
		return Supervisor{"docker", true, "Restart follows the container's restart policy; stop means the container exits."}
	case os.Getenv("KUBERNETES_SERVICE_HOST") != "":
		return Supervisor{"kubernetes", true, "The pod is managed by the cluster; restart replaces the process inside the container."}
	}
	return Supervisor{"none", false, "Nothing supervises this process: after Stop, start it again with the command below."}
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func (s *Server) serviceInfo() map[string]any {
	exe, _ := os.Executable()
	dhcp := "off"
	if s.Cfg.DHCPMode != "off" {
		dhcp = ":" + strconv.Itoa(s.Cfg.DHCPPort) + " " + s.Cfg.DHCPMode
	}
	return map[string]any{
		"running":        true,
		"pid":            os.Getpid(),
		"uptime_seconds": int(time.Since(s.Started).Seconds()),
		"started":        s.Started,
		"version":        Version,
		"goos":           runtime.GOOS,
		"goarch":         runtime.GOARCH,
		"exe":            exe,
		"args":           os.Args,
		"controllable":   s.Control != nil,
		"command":        s.serviceCommand(),
		"supervisor":     detectSupervisor(),
		"listen": map[string]string{
			"http": s.Addr,
			"tftp": ":" + strconv.Itoa(s.Cfg.TFTPPort),
			"dhcp": dhcp,
		},
	}
}

func (s *Server) handleService(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.serviceInfo())
}

// handleServiceAction accepts restart or stop. It answers first and acts
// afterwards, so the browser always gets a reply before the socket dies.
func (s *Server) handleServiceAction(w http.ResponseWriter, r *http.Request) {
	action := r.PathValue("action")
	if action != "restart" && action != "stop" {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]any{"error": "action must be restart or stop"})
		return
	}
	if s.Control == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		writeJSON(w, map[string]any{"error": "this process cannot control itself"})
		return
	}
	s.Log.Warn("console requested "+action, "from", r.RemoteAddr)
	ctl := s.Control
	go func() {
		time.Sleep(350 * time.Millisecond)
		ctl(action)
	}()
	note := "restarting; the console will reconnect on its own"
	if action == "stop" {
		note = "stopping; this console will go offline"
	}
	writeJSON(w, map[string]any{"ok": true, "action": action, "note": note})
}

// serviceCommand is the paste-ready line that starts this server again with
// the same arguments, for the Stop dialog.
func (s *Server) serviceCommand() string {
	exe, err := os.Executable()
	if err != nil || len(os.Args) < 2 {
		return "pxeboot serve"
	}
	return exe + " " + strings.Join(os.Args[1:], " ")
}
