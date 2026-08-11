// Package world discovers Palworld world saves on this machine and imports
// them into the managed dedicated server.
//
// A world is a folder containing Level.sav (plus LevelMeta.sav, Players/,
// and — for co-op saves — WorldOption.sav). The dedicated server loads the
// world named by DedicatedServerName in GameUserSettings.ini from
// Pal/Saved/SaveGames/0/<name>. Co-op saves live per Steam account under
// %LOCALAPPDATA%\Pal\Saved\SaveGames\<steamid>\<worldid>.
//
// Caveats surfaced to the UI, not solved here: WorldOption.sav overrides
// PalWorldSettings.ini while present, and a co-op host's character keeps the
// fixed id ...0001 that a dedicated server will not recognize as them.
package world

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"palserver-manager/internal/config"
	"palserver-manager/internal/sav"
)

// World describes one discovered world save.
type World struct {
	ID             string    `json:"id"`     // folder name, referenced by DedicatedServerName
	Path           string    `json:"path"`   // absolute folder path
	Source         string    `json:"source"` // "server" | "coop"
	ModTime        time.Time `json:"modTime"`
	SizeMB         float64   `json:"sizeMB"`
	Players        int       `json:"players"`
	HasWorldOption bool      `json:"hasWorldOption"`
	Active         bool      `json:"active"`
}

// ServerWorldsDir is where the dedicated server keeps its worlds.
func ServerWorldsDir(gameDir string) string {
	return filepath.Join(gameDir, "Pal", "Saved", "SaveGames", "0")
}

// coopSaveRoot is where the local Palworld game client keeps co-op /
// single-player saves ("" if unknown on this platform).
func coopSaveRoot() string {
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		return ""
	}
	return filepath.Join(local, "Pal", "Saved", "SaveGames")
}

// Inspect validates that path is a world folder and summarizes it.
func Inspect(path string) (World, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return World{}, err
	}
	if _, err := os.Stat(filepath.Join(abs, "Level.sav")); err != nil {
		return World{}, fmt.Errorf("%s: Level.sav가 없어 월드 폴더가 아닙니다", abs)
	}
	w := World{ID: filepath.Base(abs), Path: abs}
	if info, err := os.Stat(filepath.Join(abs, "Level.sav")); err == nil {
		w.ModTime = info.ModTime()
	}
	if _, err := os.Stat(filepath.Join(abs, "WorldOption.sav")); err == nil {
		w.HasWorldOption = true
	}
	if entries, err := os.ReadDir(filepath.Join(abs, "Players")); err == nil {
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".sav") {
				w.Players++
			}
		}
	}
	var size int64
	_ = filepath.Walk(abs, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			size += info.Size()
		}
		return nil
	})
	w.SizeMB = float64(size) / (1024 * 1024)
	return w, nil
}

// Discover lists worlds already on the server plus co-op saves found on this
// machine, newest first. The active server world is flagged.
func Discover(gameDir string) []World {
	active := ActiveWorld(gameDir)
	var out []World

	if entries, err := os.ReadDir(ServerWorldsDir(gameDir)); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			w, err := Inspect(filepath.Join(ServerWorldsDir(gameDir), e.Name()))
			if err != nil {
				continue
			}
			w.Source = "server"
			w.Active = w.ID == active
			out = append(out, w)
		}
	}

	if root := coopSaveRoot(); root != "" {
		if accounts, err := os.ReadDir(root); err == nil {
			for _, acct := range accounts {
				if !acct.IsDir() {
					continue
				}
				worlds, err := os.ReadDir(filepath.Join(root, acct.Name()))
				if err != nil {
					continue
				}
				for _, e := range worlds {
					if !e.IsDir() {
						continue
					}
					w, err := Inspect(filepath.Join(root, acct.Name(), e.Name()))
					if err != nil {
						continue
					}
					w.Source = "coop"
					out = append(out, w)
				}
			}
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i].ModTime.After(out[j].ModTime) })
	return out
}

// PlayerFile describes one Players/*.sav entry of the active world. Name and
// Level are filled in by the caller from the world's character map.
type PlayerFile struct {
	ID      string    `json:"id"`
	ModTime time.Time `json:"modTime"`
	SizeKB  int64     `json:"sizeKB"`
	Name    string    `json:"name"`
	Level   int       `json:"level"`
}

// SteamIDFromPath extracts the host's SteamID64 from a co-op world path:
// the game stores co-op saves under %LOCALAPPDATA%\Pal\Saved\SaveGames\
// <steamid64>\<worldid>, so the world folder's parent names the account.
// Returns "" when the path doesn't look like a co-op save.
func SteamIDFromPath(worldPath string) string {
	abs, err := filepath.Abs(worldPath)
	if err != nil {
		return ""
	}
	parent := filepath.Base(filepath.Dir(abs))
	if len(parent) == 17 && strings.HasPrefix(parent, "7656") &&
		strings.Trim(parent, "0123456789") == "" {
		return parent
	}
	return ""
}

// PlayerFileIDs lists the player ids present in a server world's Players
// folder (excluding the co-op host slot and DPS sidecars).
func PlayerFileIDs(gameDir, worldID string) []string {
	entries, err := os.ReadDir(filepath.Join(ServerWorldsDir(gameDir), worldID, "Players"))
	if err != nil {
		return nil
	}
	var ids []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || name == coopHostFile ||
			!strings.HasSuffix(name, ".sav") || strings.HasSuffix(name, "_dps.sav") {
			continue
		}
		ids = append(ids, strings.TrimSuffix(name, ".sav"))
	}
	return ids
}

// coopHostFile is the co-op host's fixed player id as a filename.
const coopHostFile = "00000000000000000000000000000001.sav"

// HostFixInfo reports whether the active world still contains an unbound
// co-op host character, and which other player ids could take it over.
type HostFixInfo struct {
	NeedsFix   bool         `json:"needsFix"`
	WorldDir   string       `json:"-"`
	Candidates []PlayerFile `json:"candidates"`
}

// HostFixCandidates inspects the active world for the co-op host situation.
// excludeIDs are player ids that came with the world at import time — the
// host's co-op friends. Their files must never be offered as a rebind target:
// only a file created by joining this server (a fresh, account-derived id)
// is valid, and offering friends' files invites swapping the host onto a
// friend's account.
func HostFixCandidates(gameDir string, excludeIDs []string) HostFixInfo {
	info := HostFixInfo{}
	active := ActiveWorld(gameDir)
	if active == "" {
		return info
	}
	worldDir := filepath.Join(ServerWorldsDir(gameDir), active)
	playersDir := filepath.Join(worldDir, "Players")
	if _, err := os.Stat(filepath.Join(playersDir, coopHostFile)); err != nil {
		return info
	}
	info.NeedsFix = true
	info.WorldDir = worldDir
	excluded := make(map[string]bool, len(excludeIDs))
	for _, id := range excludeIDs {
		excluded[strings.ToUpper(id)] = true
	}
	entries, err := os.ReadDir(playersDir)
	if err != nil {
		return info
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || name == coopHostFile ||
			!strings.HasSuffix(name, ".sav") || strings.HasSuffix(name, "_dps.sav") {
			continue
		}
		if excluded[strings.ToUpper(strings.TrimSuffix(name, ".sav"))] {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		info.Candidates = append(info.Candidates, PlayerFile{
			ID:      strings.TrimSuffix(name, ".sav"),
			ModTime: fi.ModTime(),
			SizeKB:  fi.Size() / 1024,
		})
	}
	sort.Slice(info.Candidates, func(i, j int) bool {
		return info.Candidates[i].ModTime.After(info.Candidates[j].ModTime)
	})
	return info
}

// StaleBuildings reports how many structures in the active world are still
// owned by the co-op host id. A world imported before v0.4.6 has its whole
// base in this state: storage boxes show an empty owner name and refuse to
// open. Returns 0 when there is nothing to repair.
func StaleBuildings(gameDir string) (int, string) {
	active := ActiveWorld(gameDir)
	if active == "" {
		return 0, ""
	}
	worldDir := filepath.Join(ServerWorldsDir(gameDir), active)
	raw, err := os.ReadFile(filepath.Join(worldDir, "Level.sav"))
	if err != nil {
		return 0, ""
	}
	n, err := sav.CountStaleBuildings(raw, sav.CoopHostID)
	if err != nil {
		return 0, ""
	}
	return n, worldDir
}

// BackupWorld copies the active world folder into <installBase>/backups,
// returning the backup path.
func BackupWorld(worldDir, backupRoot string) (string, error) {
	return Backup(worldDir, backupRoot, "hostfix")
}

// skippedInBackup are world subfolders a snapshot does not need: the game's
// own rolling backups (which would multiply every snapshot's size) and its
// transactional-save scratch areas.
var skippedInBackup = map[string]bool{
	"backup":          true,
	"world_save_bak":  true,
	"world_save_temp": true,
}

// Backup snapshots a world into backupRoot as <world>-<tag>-<timestamp>.
func Backup(worldDir, backupRoot, tag string) (string, error) {
	stamp := time.Now().Format("2006-01-02-150405")
	dest := filepath.Join(backupRoot, filepath.Base(worldDir)+"-"+tag+"-"+stamp)
	if err := os.MkdirAll(backupRoot, 0o755); err != nil {
		return "", err
	}
	if err := copyTreeSkip(worldDir, dest, skippedInBackup, io.Discard); err != nil {
		os.RemoveAll(dest)
		return "", err
	}
	return dest, nil
}

// PruneBackups deletes all but the newest keep snapshots carrying tag,
// returning how many were removed.
func PruneBackups(backupRoot, tag string, keep int) int {
	entries, err := os.ReadDir(backupRoot)
	if err != nil {
		return 0
	}
	var names []string
	for _, e := range entries {
		// Names end with -<tag>-<timestamp>, so sorting by name is
		// chronological within a tag.
		if e.IsDir() && strings.Contains(e.Name(), "-"+tag+"-") {
			names = append(names, e.Name())
		}
	}
	if len(names) <= keep {
		return 0
	}
	sort.Strings(names)
	removed := 0
	for _, name := range names[:len(names)-keep] {
		if os.RemoveAll(filepath.Join(backupRoot, name)) == nil {
			removed++
		}
	}
	return removed
}

// CountBackups reports how many snapshots carrying tag exist.
func CountBackups(backupRoot, tag string) int {
	entries, err := os.ReadDir(backupRoot)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() && strings.Contains(e.Name(), "-"+tag+"-") {
			n++
		}
	}
	return n
}

// WorldModTime reports when the world was last written, used to skip
// snapshots of an idle world.
func WorldModTime(worldDir string) time.Time {
	info, err := os.Stat(filepath.Join(worldDir, "Level.sav"))
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// ActiveWorld reads DedicatedServerName from GameUserSettings.ini, or "".
func ActiveWorld(gameDir string) string {
	b, err := os.ReadFile(config.LocalSettingsPath(gameDir))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if v, ok := strings.CutPrefix(line, "DedicatedServerName="); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// SetActive points DedicatedServerName at the given world id, preserving the
// rest of GameUserSettings.ini (the server writes its own keys there).
func SetActive(gameDir, id string) error {
	const section = "[/Script/Pal.PalGameLocalSettings]"
	path := config.LocalSettingsPath(gameDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		content := section + "\nDedicatedServerName=" + id + "\n"
		return os.WriteFile(path, []byte(content), 0o644)
	}
	if err != nil {
		return err
	}

	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	replaced, sectionAt := false, -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == section {
			sectionAt = i
		}
		if strings.HasPrefix(trimmed, "DedicatedServerName=") {
			lines[i] = "DedicatedServerName=" + id
			replaced = true
		}
	}
	if !replaced {
		if sectionAt >= 0 {
			lines = append(lines[:sectionAt+1], append([]string{"DedicatedServerName=" + id}, lines[sectionAt+1:]...)...)
		} else {
			lines = append(lines, section, "DedicatedServerName="+id)
		}
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644)
}

// Import makes the world at srcPath the server's active world. Worlds already
// in the server's SaveGames are just activated; anything else is copied in
// first. keepWorldOption controls whether a co-op world's embedded settings
// (WorldOption.sav, which overrides PalWorldSettings.ini) survive the copy.
// Progress goes to log. Returns the imported world's id.
func Import(srcPath, gameDir string, keepWorldOption bool, log io.Writer) (string, error) {
	src, err := Inspect(srcPath)
	if err != nil {
		return "", err
	}
	destRoot := ServerWorldsDir(gameDir)

	srcAbs, _ := filepath.Abs(src.Path)
	rootAbs, _ := filepath.Abs(destRoot)
	if filepath.Dir(srcAbs) == rootAbs {
		// Already a server world — just switch to it.
		if err := SetActive(gameDir, src.ID); err != nil {
			return "", err
		}
		fmt.Fprintf(log, "활성 월드를 %s(으)로 변경했습니다.\n", src.ID)
		return src.ID, nil
	}

	dest := filepath.Join(destRoot, src.ID)
	if _, err := os.Stat(dest); err == nil {
		return "", fmt.Errorf("서버에 같은 이름의 월드가 이미 있습니다: %s (폴더를 정리하거나 이름을 바꿔 주세요)", dest)
	}
	fmt.Fprintf(log, "월드 복사: %s\n  -> %s (%.1f MB)\n", srcAbs, dest, src.SizeMB)
	if err := copyTree(srcAbs, dest, log); err != nil {
		os.RemoveAll(dest) // don't leave a half-copied world behind
		return "", err
	}
	if !keepWorldOption {
		if err := os.Remove(filepath.Join(dest, "WorldOption.sav")); err == nil {
			fmt.Fprintln(log, "WorldOption.sav 삭제 — 패널의 서버 설정(PalWorldSettings.ini)이 적용됩니다.")
		}
	} else if src.HasWorldOption {
		fmt.Fprintln(log, "WorldOption.sav 유지 — 월드에 저장된 설정이 패널 설정보다 우선합니다.")
	}
	if err := SetActive(gameDir, src.ID); err != nil {
		return "", err
	}
	fmt.Fprintf(log, "가져오기 완료. 활성 월드: %s\n", src.ID)
	return src.ID, nil
}

// copyTree copies a directory recursively, logging progress every ~64MB.
func copyTree(src, dest string, log io.Writer) error {
	return copyTreeSkip(src, dest, nil, log)
}

// copyTreeSkip copies a directory recursively, omitting top-level entries
// named in skip.
func copyTreeSkip(src, dest string, skip map[string]bool, log io.Writer) error {
	var copied int64
	var lastReport int64
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if skip[strings.Split(filepath.ToSlash(rel), "/")[0]] {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dest, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.Create(target)
		if err != nil {
			return err
		}
		defer out.Close()
		n, err := io.Copy(out, in)
		if err != nil {
			return err
		}
		copied += n
		if copied-lastReport > 64*1024*1024 {
			lastReport = copied
			fmt.Fprintf(log, "  ... %.0f MB 복사됨\n", float64(copied)/(1024*1024))
		}
		return out.Close()
	})
}
