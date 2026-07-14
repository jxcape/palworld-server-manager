// Package steam installs and updates the Palworld dedicated server via SteamCMD.
//
// It bootstraps SteamCMD itself (downloading + extracting the small platform
// bootstrap on first use), then drives `app_update 2394010` to install or
// patch the server into the manager's working directory.
package steam

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// PalServerAppID is the Steam app id of the Palworld dedicated server.
const PalServerAppID = "2394010"

// Manager owns a single install directory containing both SteamCMD and the
// installed Palworld server.
type Manager struct {
	Dir string
}

// New returns a Manager rooted at dir.
func New(dir string) *Manager { return &Manager{Dir: dir} }

func (m *Manager) steamDir() string { return filepath.Join(m.Dir, "steamcmd") }

// SteamCMDPath is the path to the SteamCMD executable for the current OS.
func (m *Manager) SteamCMDPath() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(m.steamDir(), "steamcmd.exe")
	}
	return filepath.Join(m.steamDir(), "steamcmd.sh")
}

// PalServerBinary is the path to the installed dedicated-server launcher.
func (m *Manager) PalServerBinary() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(m.Dir, "PalServer.exe")
	}
	return filepath.Join(m.Dir, "PalServer.sh")
}

// Installed reports whether the Palworld server launcher is present.
func (m *Manager) Installed() bool {
	_, err := os.Stat(m.PalServerBinary())
	return err == nil
}

func steamCMDURL() (string, bool) {
	switch runtime.GOOS {
	case "windows":
		return "https://steamcdn-a.akamaihd.net/client/installer/steamcmd.zip", true
	case "linux":
		return "https://steamcdn-a.akamaihd.net/client/installer/steamcmd_linux.tar.gz", false
	case "darwin":
		return "https://steamcdn-a.akamaihd.net/client/installer/steamcmd_osx.tar.gz", false
	default:
		return "", false
	}
}

// EnsureSteamCMD downloads and extracts SteamCMD if it is not already present,
// writing progress lines to log.
func (m *Manager) EnsureSteamCMD(ctx context.Context, log io.Writer) error {
	if _, err := os.Stat(m.SteamCMDPath()); err == nil {
		fmt.Fprintln(log, "SteamCMD already present.")
		return nil
	}
	url, isZip := steamCMDURL()
	if url == "" {
		return fmt.Errorf("unsupported OS %q for SteamCMD", runtime.GOOS)
	}
	if err := os.MkdirAll(m.steamDir(), 0o755); err != nil {
		return err
	}
	fmt.Fprintf(log, "Downloading SteamCMD from %s\n", url)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed: %s", resp.Status)
	}
	if isZip {
		if err := extractZip(resp.Body, m.steamDir()); err != nil {
			return err
		}
	} else {
		if err := extractTarGz(resp.Body, m.steamDir()); err != nil {
			return err
		}
		_ = os.Chmod(m.SteamCMDPath(), 0o755)
	}
	fmt.Fprintln(log, "SteamCMD ready.")
	return nil
}

// InstallOrUpdate runs SteamCMD to install or patch the Palworld server,
// streaming SteamCMD's stdout/stderr to log.
func (m *Manager) InstallOrUpdate(ctx context.Context, log io.Writer) error {
	if err := m.EnsureSteamCMD(ctx, log); err != nil {
		return err
	}
	absDir, err := filepath.Abs(m.Dir)
	if err != nil {
		return err
	}
	// force_install_dir must precede login; validate repairs partial installs.
	args := []string{
		"+force_install_dir", absDir,
		"+login", "anonymous",
		"+app_update", PalServerAppID, "validate",
		"+quit",
	}
	fmt.Fprintf(log, "Running: steamcmd %s\n", strings.Join(args, " "))
	cmd := exec.CommandContext(ctx, m.SteamCMDPath(), args...)
	cmd.Dir = m.steamDir()
	cmd.Stdout = log
	cmd.Stderr = log
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("steamcmd app_update: %w", err)
	}
	if !m.Installed() {
		return fmt.Errorf("steamcmd finished but %s is missing", m.PalServerBinary())
	}
	fmt.Fprintln(log, "Palworld server installed/updated.")
	return nil
}

func extractZip(r io.Reader, dest string) error {
	tmp, err := os.CreateTemp("", "steamcmd-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, r); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	zr, err := zip.OpenReader(tmp.Name())
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if err := writeMember(dest, f.Name, f.FileInfo().IsDir(), f.Mode(), func() (io.ReadCloser, error) {
			return f.Open()
		}); err != nil {
			return err
		}
	}
	return nil
}

func extractTarGz(r io.Reader, dest string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		isDir := hdr.Typeflag == tar.TypeDir
		if err := writeMember(dest, hdr.Name, isDir, os.FileMode(hdr.Mode), func() (io.ReadCloser, error) {
			return io.NopCloser(tr), nil
		}); err != nil {
			return err
		}
	}
}

// writeMember safely writes one archive entry under dest, rejecting paths that
// would escape the destination directory (zip-slip).
func writeMember(dest, name string, isDir bool, mode os.FileMode, open func() (io.ReadCloser, error)) error {
	target := filepath.Join(dest, name)
	if !strings.HasPrefix(target, filepath.Clean(dest)+string(os.PathSeparator)) && target != filepath.Clean(dest) {
		return fmt.Errorf("unsafe archive path %q", name)
	}
	if isDir {
		return os.MkdirAll(target, 0o755)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	rc, err := open()
	if err != nil {
		return err
	}
	defer rc.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode|0o200)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, rc)
	return err
}
