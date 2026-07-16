// Package config builds and writes Palworld's PalWorldSettings.ini.
//
// Palworld stores every gameplay tunable inside a single OptionSettings=(...)
// line under the [/Script/Pal.PalGameWorldSettings] section. A single typo in
// that line makes the server silently fall back to stock defaults, so this
// package owns the formatting: callers hand us plain values, we emit correct
// literals (quoted strings, %.6f floats, True/False bools, raw enum tokens).
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// Kind controls how a plain value is rendered into an ini literal.
type Kind int

const (
	KindString Kind = iota // rendered quoted:   ServerName="My Server"
	KindFloat              // rendered %.6f:      ExpRate=2.000000
	KindInt                // rendered %d:        ServerPlayerMaxNum=32
	KindBool               // rendered True/False: bIsPvP=True
	KindEnum               // rendered raw token: DeathPenalty=All
)

// Setting is a single OptionSettings entry.
type Setting struct {
	Key   string
	Kind  Kind
	Value string // literal exactly as it appears inside OptionSettings=(...)
}

// Settings is the full ordered OptionSettings set.
type Settings struct {
	items []Setting
	index map[string]int
}

// Defaults returns every OptionSettings key with Palworld's stock values.
// The full set is always written so the generated ini is valid even when the
// user only tweaks a handful of fields.
func Defaults() *Settings {
	defs := []Setting{
		{"Difficulty", KindEnum, "None"},
		{"DayTimeSpeedRate", KindFloat, "1.000000"},
		{"NightTimeSpeedRate", KindFloat, "1.000000"},
		{"ExpRate", KindFloat, "1.000000"},
		{"PalCaptureRate", KindFloat, "1.000000"},
		{"PalSpawnNumRate", KindFloat, "1.000000"},
		{"PalDamageRateAttack", KindFloat, "1.000000"},
		{"PalDamageRateDefense", KindFloat, "1.000000"},
		{"PlayerDamageRateAttack", KindFloat, "1.000000"},
		{"PlayerDamageRateDefense", KindFloat, "1.000000"},
		{"PlayerStomachDecreaceRate", KindFloat, "1.000000"},
		{"PlayerStaminaDecreaceRate", KindFloat, "1.000000"},
		{"PlayerAutoHPRegeneRate", KindFloat, "1.000000"},
		{"PlayerAutoHpRegeneRateInSleep", KindFloat, "1.000000"},
		{"PalStomachDecreaceRate", KindFloat, "1.000000"},
		{"PalStaminaDecreaceRate", KindFloat, "1.000000"},
		{"PalAutoHPRegeneRate", KindFloat, "1.000000"},
		{"PalAutoHpRegeneRateInSleep", KindFloat, "1.000000"},
		{"BuildObjectDamageRate", KindFloat, "1.000000"},
		{"BuildObjectDeteriorationDamageRate", KindFloat, "1.000000"},
		{"CollectionDropRate", KindFloat, "1.000000"},
		{"CollectionObjectHpRate", KindFloat, "1.000000"},
		{"CollectionObjectRespawnSpeedRate", KindFloat, "1.000000"},
		{"EnemyDropItemRate", KindFloat, "1.000000"},
		{"DeathPenalty", KindEnum, "All"},
		{"bEnablePlayerToPlayerDamage", KindBool, "False"},
		{"bEnableFriendlyFire", KindBool, "False"},
		{"bEnableInvaderEnemy", KindBool, "True"},
		{"bActiveUNKO", KindBool, "False"},
		{"bEnableAimAssistPad", KindBool, "True"},
		{"bEnableAimAssistKeyboard", KindBool, "False"},
		{"DropItemMaxNum", KindInt, "3000"},
		{"DropItemMaxNum_UNKO", KindInt, "100"},
		{"BaseCampMaxNum", KindInt, "128"},
		{"BaseCampWorkerMaxNum", KindInt, "15"},
		{"DropItemAliveMaxHours", KindFloat, "1.000000"},
		{"bAutoResetGuildNoOnlinePlayers", KindBool, "False"},
		{"AutoResetGuildTimeNoOnlinePlayers", KindFloat, "72.000000"},
		{"GuildPlayerMaxNum", KindInt, "20"},
		{"PalEggDefaultHatchingTime", KindFloat, "72.000000"},
		{"WorkSpeedRate", KindFloat, "1.000000"},
		{"bIsMultiplay", KindBool, "False"},
		{"bIsPvP", KindBool, "False"},
		{"bCanPickupOtherGuildDeathPenaltyDrop", KindBool, "False"},
		{"bEnableNonLoginPenalty", KindBool, "True"},
		{"bEnableFastTravel", KindBool, "True"},
		{"bIsStartLocationSelectByMap", KindBool, "True"},
		{"bExistPlayerAfterLogout", KindBool, "False"},
		{"bEnableDefenseOtherGuildPlayer", KindBool, "False"},
		{"CoopPlayerMaxNum", KindInt, "4"},
		{"ServerPlayerMaxNum", KindInt, "32"},
		{"ServerName", KindString, `"Default Palworld Server"`},
		{"ServerDescription", KindString, `""`},
		{"AdminPassword", KindString, `""`},
		{"ServerPassword", KindString, `""`},
		{"PublicPort", KindInt, "8211"},
		{"PublicIP", KindString, `""`},
		{"RCONEnabled", KindBool, "False"},
		{"RCONPort", KindInt, "25575"},
		{"Region", KindString, `""`},
		{"bUseAuth", KindBool, "True"},
		{"BanListURL", KindString, `"https://api.palworldgame.com/api/banlist.txt"`},
		{"RESTAPIEnabled", KindBool, "False"},
		{"RESTAPIPort", KindInt, "8212"},
	}
	s := &Settings{
		items: make([]Setting, len(defs)),
		index: make(map[string]int, len(defs)),
	}
	copy(s.items, defs)
	for i, it := range s.items {
		s.index[it.Key] = i
	}
	return s
}

// Kind reports the Kind of a key, or (0, false) if unknown.
func (s *Settings) Kind(key string) (Kind, bool) {
	i, ok := s.index[key]
	if !ok {
		return 0, false
	}
	return s.items[i].Kind, true
}

// Set updates key with a plain (unformatted) user value, rendering the correct
// ini literal for the key's Kind. It errors on unknown keys or unparseable
// numeric input.
func (s *Settings) Set(key, plain string) error {
	i, ok := s.index[key]
	if !ok {
		return fmt.Errorf("unknown setting %q", key)
	}
	lit, err := format(s.items[i].Kind, plain)
	if err != nil {
		return fmt.Errorf("setting %q: %w", key, err)
	}
	s.items[i].Value = lit
	return nil
}

// Apply sets every key in overrides, stopping at the first error.
func (s *Settings) Apply(overrides map[string]string) error {
	for k, v := range overrides {
		if err := s.Set(k, v); err != nil {
			return err
		}
	}
	return nil
}

// Display returns the plain (unquoted) value of a key for round-tripping back
// into a form field.
func (s *Settings) Display(key string) string {
	i, ok := s.index[key]
	if !ok {
		return ""
	}
	it := s.items[i]
	if it.Kind == KindString {
		return unquote(it.Value)
	}
	return it.Value
}

// OptionSettings renders the inner (Key=Value,...) payload.
func (s *Settings) OptionSettings() string {
	parts := make([]string, len(s.items))
	for i, it := range s.items {
		parts[i] = it.Key + "=" + it.Value
	}
	return "(" + strings.Join(parts, ",") + ")"
}

// INI renders the full PalWorldSettings.ini file content.
func (s *Settings) INI() string {
	return "[/Script/Pal.PalGameWorldSettings]\n" +
		"OptionSettings=" + s.OptionSettings() + "\n"
}

func platformConfigDir(installDir string) string {
	sub := "LinuxServer"
	if runtime.GOOS == "windows" {
		sub = "WindowsServer"
	}
	return filepath.Join(installDir, "Pal", "Saved", "Config", sub)
}

// ConfigPath returns the platform-specific PalWorldSettings.ini path under an
// installed server directory.
func ConfigPath(installDir string) string {
	return filepath.Join(platformConfigDir(installDir), "PalWorldSettings.ini")
}

// LocalSettingsPath returns the platform-specific GameUserSettings.ini path,
// which holds DedicatedServerName — the folder name of the world the server
// loads from Pal/Saved/SaveGames/0/.
func LocalSettingsPath(installDir string) string {
	return filepath.Join(platformConfigDir(installDir), "GameUserSettings.ini")
}

// Write persists the ini to its platform-specific location, creating parent
// directories as needed.
func (s *Settings) Write(installDir string) error {
	path := ConfigPath(installDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(s.INI()), 0o644)
}

func format(k Kind, plain string) (string, error) {
	plain = strings.TrimSpace(plain)
	switch k {
	case KindString:
		return `"` + strings.ReplaceAll(plain, `"`, `\"`) + `"`, nil
	case KindFloat:
		f, err := strconv.ParseFloat(plain, 64)
		if err != nil {
			return "", fmt.Errorf("expected a number, got %q", plain)
		}
		return fmt.Sprintf("%.6f", f), nil
	case KindInt:
		n, err := strconv.Atoi(plain)
		if err != nil {
			return "", fmt.Errorf("expected an integer, got %q", plain)
		}
		return strconv.Itoa(n), nil
	case KindBool:
		switch strings.ToLower(plain) {
		case "true", "1", "on", "yes":
			return "True", nil
		case "false", "0", "off", "no", "":
			return "False", nil
		default:
			return "", fmt.Errorf("expected a boolean, got %q", plain)
		}
	case KindEnum:
		return plain, nil
	default:
		return plain, nil
	}
}

func unquote(v string) string {
	if len(v) >= 2 && strings.HasPrefix(v, `"`) && strings.HasSuffix(v, `"`) {
		return strings.ReplaceAll(v[1:len(v)-1], `\"`, `"`)
	}
	return v
}
