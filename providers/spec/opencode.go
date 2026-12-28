// SPDX-License-Identifier: MIT
// Derived from IAPro Nexus; see NOTICE.

package spec

import (
	"path/filepath"
	"time"

	"github.com/IAPro-Community/IAPro-SDK/runtime"
)

var opencodeSpec = Spec{
	ClearLine:        "\x15",
	ID:               "opencode",
	DisplayName:      "OpenCode",
	ShortBadge:       "OPENCD",
	InstallGuideURL:  "https://opencode.ai",
	AuthKind:         AuthKindOAuthCLI,
	LoginCommand:     func() []string { return []string{"providers", "login"} },
	BinaryCandidates: []string{"opencode"},
	EnvKeys: func(profileHome, binDir, profileName string) map[string]string {
		return map[string]string{
			"HOME":                profileHome,
			"USERPROFILE":         profileHome,
			"OPENCODE_HOME":       profileHome,
			"OPENCODE_CONFIG_DIR": filepath.Join(profileHome, ".config", "opencode"),
			"XDG_DATA_HOME":       filepath.Join(profileHome, ".local", "share"),
			"XDG_CACHE_HOME":      filepath.Join(profileHome, ".cache"),
			"AI_PROFILE":          profileName,
			"AI_PROVIDER":         "opencode",
			"PATH":                runtime.EnhancedPATH(binDir),
		}
	},
	Kickoff: func(prompt string) []string {
		return []string{"run", prompt}
	},
	Resume: func(sessionID string) []string {
		return []string{"-s", sessionID}
	},
	AutoApproval: []string{"--auto"},
	// OpenCode read-only behavior is configured through per-agent permissions,
	// not a provider-wide --permission-mode CLI flag. Native read-only review
	// remains unsupported until Agent Projection can materialize and verify a
	// permission-scoped review agent.
	ReviewMode:    nil,
	Quota:         QuotaUnsupported,
	KnownVersions: []string{"1.18.30"},
	ModelGroups: []ModelGroupSpec{
		{
			Key:         "",
			DisplayName: "OpenCode",
			Tier:        GroupTierPrimary,
		},
	},
	QuotaPolicy: QuotaPolicy{
		DefaultTTL:   5 * time.Minute,
		ProbeTimeout: 8 * time.Second,
	},
	HistorySyncPolicy: HistorySyncPolicy{
		Mode:            HistorySyncNone,
		RootSubdir:      ".local/share/opencode",
		SharedPaths:     []string{"session", "sessions", "storage/session", "storage/message"},
		CredentialPaths: []string{"auth.json", "opencode.db"},
	},
}
