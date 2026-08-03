// Package steam installs and updates the Palworld dedicated server via SteamCMD.
//
// It bootstraps SteamCMD itself (downloading + extracting the small platform
// bootstrap on first use), then drives `app_update 2394010` to install or
// patch the server. Layout under the manager directory:
//
//	<dir>/steamcmd/  SteamCMD bootstrap
//	<dir>/server/    the game install (force_install_dir target)
//
// The two must be separate siblings: SteamCMD rejects a force_install_dir
// that contains its own folder ("Please set the game install path to
// something other than the Steam install folder") and silently installs to
// its default library instead.
package steam

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

// GameDir is the directory the Palworld server itself is installed into.
func (m *Manager) GameDir() string { return filepath.Join(m.Dir, "server") }

// SteamCMDPath is the path to the SteamCMD executable for the current OS.
func (m *Manager) SteamCMDPath() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(m.steamDir(), "steamcmd.exe")
	}
	return filepath.Join(m.steamDir(), "steamcmd.sh")
}

func palServerBinaryName() string {
	if runtime.GOOS == "windows" {
		return "PalServer.exe"
	}
	return "PalServer.sh"
}

// PalServerBinary is the path to the installed dedicated-server launcher.
func (m *Manager) PalServerBinary() string {
	return filepath.Join(m.GameDir(), palServerBinaryName())
}

// Installed reports whether the Palworld server launcher is present.
func (m *Manager) Installed() bool {
	_, err := os.Stat(m.PalServerBinary())
	return err == nil
}

// legacyGameDir is where SteamCMD dropped the game when older versions of this
// manager pointed force_install_dir at the steamcmd folder's parent and
// SteamCMD fell back to its own default library.
func (m *Manager) legacyGameDir() string {
	return filepath.Join(m.steamDir(), "steamapps", "common", "PalServer")
}

// MigrateLegacyInstall moves a game install stranded in steamcmd's own library
// (see legacyGameDir) into GameDir, bringing the app manifest along so the
// next update validates in place instead of re-downloading. Best-effort: on
// any failure it logs and returns, and the next install downloads fresh.
func (m *Manager) MigrateLegacyInstall(log io.Writer) {
	if m.Installed() {
		return
	}
	legacy := m.legacyGameDir()
	if _, err := os.Stat(filepath.Join(legacy, palServerBinaryName())); err != nil {
		return
	}
	if err := os.Rename(legacy, m.GameDir()); err != nil {
		fmt.Fprintf(log, "Found a previous server install at %s but could not move it: %v\n", legacy, err)
		return
	}
	manifest := "appmanifest_" + PalServerAppID + ".acf"
	oldManifest := filepath.Join(m.steamDir(), "steamapps", manifest)
	newManifestDir := filepath.Join(m.GameDir(), "steamapps")
	if err := os.MkdirAll(newManifestDir, 0o755); err == nil {
		_ = os.Rename(oldManifest, filepath.Join(newManifestDir, manifest))
	}
	fmt.Fprintf(log, "Moved existing server install:\n  %s\n  -> %s\n", legacy, m.GameDir())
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
	// A freshly extracted SteamCMD updates itself on its first run, and any
	// app_update issued in that same session fails with "Missing
	// configuration". Burn one run here so the real install starts against a
	// ready client.
	fmt.Fprintln(log, "Initializing SteamCMD (first-run self-update)...")
	warmup := exec.CommandContext(ctx, m.SteamCMDPath(), "+quit")
	warmup.Dir = m.steamDir()
	warmup.Stdout = log
	warmup.Stderr = log
	_ = warmup.Run() // best effort: real errors surface on the install command
	fmt.Fprintln(log, "SteamCMD ready.")
	return nil
}

// InstallOrUpdate runs SteamCMD to install or patch the Palworld server,
// streaming SteamCMD's stdout/stderr to log.
func (m *Manager) InstallOrUpdate(ctx context.Context, log io.Writer) error {
	if err := m.EnsureSteamCMD(ctx, log); err != nil {
		return err
	}
	m.MigrateLegacyInstall(log)
	gameDir, err := filepath.Abs(m.GameDir())
	if err != nil {
		return err
	}
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		return err
	}
	// force_install_dir must precede login; validate repairs partial installs.
	args := []string{
		"+force_install_dir", gameDir,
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

var buildIDRe = regexp.MustCompile(`"buildid"\s*"(\d+)"`)

// InstalledBuildID reports the Steam build id of the installed server by
// reading its app manifest, or "" when unknown (not installed / no manifest).
func (m *Manager) InstalledBuildID() string {
	b, err := os.ReadFile(filepath.Join(m.GameDir(), "steamapps", "appmanifest_"+PalServerAppID+".acf"))
	if err != nil {
		return ""
	}
	if match := buildIDRe.FindSubmatch(b); match != nil {
		return string(match[1])
	}
	return ""
}

// LatestBuildID asks Steam for the current public-branch build id of the
// server app. It runs SteamCMD (app_info_print), so it takes tens of seconds
// and needs the network.
func (m *Manager) LatestBuildID(ctx context.Context) (string, error) {
	if _, err := os.Stat(m.SteamCMDPath()); err != nil {
		return "", fmt.Errorf("steamcmd not installed yet")
	}
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, m.SteamCMDPath(),
		"+login", "anonymous",
		"+app_info_update", "1",
		"+app_info_print", PalServerAppID,
		"+quit",
	)
	cmd.Dir = m.steamDir()
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("steamcmd app_info_print: %w", err)
	}
	id, err := parsePublicBuildID(out.String())
	if err != nil {
		return "", err
	}
	return id, nil
}

// parsePublicBuildID extracts branches.public.buildid from SteamCMD's
// app_info_print VDF output.
func parsePublicBuildID(vdf string) (string, error) {
	i := strings.Index(vdf, `"public"`)
	if i < 0 {
		return "", fmt.Errorf("no public branch in app info")
	}
	if match := buildIDRe.FindStringSubmatch(vdf[i:]); match != nil {
		return match[1], nil
	}
	return "", fmt.Errorf("no buildid in public branch")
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
