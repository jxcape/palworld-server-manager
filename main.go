// Command palserver-manager runs a local control panel for a Palworld
// dedicated server. It installs/updates the server via SteamCMD, generates
// PalWorldSettings.ini from a form, and starts/stops the server — all driven
// from a web UI served on localhost from this single binary.
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"palserver-manager/internal/web"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "address the control panel listens on")
	dir := flag.String("dir", "palworld-server", "directory to install and run the Palworld server in; a relative path is resolved next to this executable")
	open := flag.Bool("open", true, "open the control panel in a browser on start")
	auth := flag.String("auth", "", "require login as user:password (mandatory when -addr is reachable from other machines)")
	flag.Parse()

	user, pass, _ := strings.Cut(*auth, ":")
	if *auth != "" && (user == "" || pass == "") {
		log.Fatal("-auth 형식은 사용자이름:비밀번호 입니다")
	}
	if err := web.RequireAuthForPublic(*addr, user, pass); err != nil {
		log.Fatal(err)
	}

	absDir, err := resolveDir(*dir)
	if err != nil {
		log.Fatalf("resolve dir: %v", err)
	}
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		log.Fatalf("create dir: %v", err)
	}

	panel := web.New(absDir)
	panel.SetAuth(user, pass)
	srv := &http.Server{Addr: *addr, Handler: panel.Handler()}

	url := "http://" + *addr
	login := "없음 (localhost 전용)"
	if user != "" {
		login = "필요 (사용자: " + user + ")"
	}
	fmt.Printf("Palworld server control panel\n  install dir: %s\n  panel:       %s\n  로그인:       %s\n", absDir, url, login)

	if *open {
		go func() {
			time.Sleep(400 * time.Millisecond)
			openBrowser(url)
		}()
	}
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

// resolveDir turns the -dir flag into an absolute path. Relative paths are
// anchored to the executable's directory, not the process working directory:
// this binary is distributed as a standalone download, and double-clicking it
// (or launching it from a shortcut) can start it with an arbitrary cwd, which
// would scatter server installs across the filesystem.
func resolveDir(dir string) (string, error) {
	if filepath.IsAbs(dir) {
		return filepath.Clean(dir), nil
	}
	exe, err := os.Executable()
	if err != nil {
		return filepath.Abs(dir)
	}
	return filepath.Join(filepath.Dir(exe), dir), nil
}

func openBrowser(url string) {
	var cmd string
	var args []string
	switch runtime.GOOS {
	case "darwin":
		cmd, args = "open", []string{url}
	case "windows":
		cmd, args = "rundll32", []string{"url.dll,FileProtocolHandler", url}
	default:
		cmd, args = "xdg-open", []string{url}
	}
	_ = exec.Command(cmd, args...).Start()
}
