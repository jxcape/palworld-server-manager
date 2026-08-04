package web

import (
	"crypto/subtle"
	"net"
	"net/http"
	"strings"
	"time"
)

// basicAuth guards the whole panel with HTTP Basic authentication. The panel
// can start/stop the server, rewrite settings and overwrite worlds, so an
// unauthenticated panel reachable from outside the machine is a takeover of
// the game server — see RequireAuthForPublic.
func basicAuth(next http.Handler, user, pass string) http.Handler {
	userHash := []byte(user)
	passHash := []byte(pass)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		// Compare both fields every time so a wrong username costs the same
		// as a wrong password.
		userOK := subtle.ConstantTimeCompare([]byte(u), userHash) == 1
		passOK := subtle.ConstantTimeCompare([]byte(p), passHash) == 1
		if !ok || !userOK || !passOK {
			// Slow down credential guessing; the panel is used by a person,
			// so a second per failure costs nothing real.
			time.Sleep(time.Second)
			w.Header().Set("WWW-Authenticate", `Basic realm="Palworld 서버 관리", charset="UTF-8"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// isLoopbackAddr reports whether a listen address only accepts connections
// from this machine.
func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return false // ":8080" listens on every interface
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// RequireAuthForPublic reports an error when addr is reachable from outside
// this machine but no credentials were given. Refusing to start beats
// silently publishing an unauthenticated control panel.
func RequireAuthForPublic(addr, user, pass string) error {
	if isLoopbackAddr(addr) || (user != "" && pass != "") {
		return nil
	}
	return &publicWithoutAuthError{addr: addr}
}

type publicWithoutAuthError struct{ addr string }

func (e *publicWithoutAuthError) Error() string {
	return "패널을 " + e.addr + " 로 열려면 로그인 정보가 필요합니다.\n" +
		"  이 주소는 다른 기기에서도 접근할 수 있고, 패널은 서버 정지·설정 변경·월드 덮어쓰기가 가능합니다.\n" +
		"  -auth 사용자이름:비밀번호 를 함께 지정하거나, -addr 127.0.0.1:8080 으로 두고 SSH 터널을 쓰세요."
}
