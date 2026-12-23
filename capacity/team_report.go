package capacitymonitor

import (
	"errors"
	"regexp"
	"time"

	"github.com/IAPro-Community/IAPro-SDK/model"
)

// TeamBinding is local-only. The host must verify enrollment, consent, and the
// current account identity before calling ProjectTeamCapacity. AssignmentID
// is an opaque server-issued UUID, not an email, profile or credential.
type TeamBinding struct {
	AssignmentID string
	Scope        model.AccountScope
}

// TeamCapacityReport is a versioned, read-only telemetry payload, not dispatch
// evidence. It deliberately excludes AccountScope and raw provider diagnostics.
type TeamCapacityReport struct {
	Version      int                  `json:"version"`
	AssignmentID string               `json:"assignment_id"`
	Provider     string               `json:"provider"`
	ObservedAt   time.Time            `json:"observed_at"`
	Windows      []TeamCapacityWindow `json:"windows"`
}

type TeamCapacityWindow struct {
	Group            string     `json:"group"`
	Kind             string     `json:"kind"`
	State            State      `json:"state"`
	RemainingPercent *float64   `json:"remaining_percent,omitempty"`
	ResetAt          *time.Time `json:"reset_at,omitempty"`
	ExpiresAt        time.Time  `json:"expires_at"`
}

var teamAssignmentID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var teamWindowKey = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// ProjectTeamCapacity projects one host-authorized observation. The host must
// supply canonical provider group/window keys, not provider display strings.
// No probe, network call, account switching or authorization occurs here.
func ProjectTeamCapacity(binding TeamBinding, snap model.UsageSnapshot, now time.Time, maxAge time.Duration) (TeamCapacityReport, error) {
	if !teamAssignmentID.MatchString(binding.AssignmentID) || !binding.Scope.Verifiable() ||
		binding.Scope != snap.AccountScope || snap.FetchedAt.IsZero() || snap.FetchedAt.After(now) ||
		len(snap.Windows) > 64 || maxAge <= 0 || maxAge > 24*time.Hour {
		return TeamCapacityReport{}, errors.New("invalid team capacity binding or observation")
	}
	switch snap.ProviderID {
	case "codex", "claude", "gemini", "agy", "opencode", "cursor", "zcode":
	default:
		return TeamCapacityReport{}, errors.New("unsupported team capacity provider")
	}
	observations, err := Observe(binding.AssignmentID, snap, nil, DefaultThresholds(), now, maxAge)
	if err != nil {
		return TeamCapacityReport{}, err
	}
	report := TeamCapacityReport{
		Version: 1, AssignmentID: binding.AssignmentID, Provider: snap.ProviderID,
		ObservedAt: snap.FetchedAt.UTC(), Windows: make([]TeamCapacityWindow, 0, len(observations)),
	}
	for i, obs := range observations {
		if !teamWindowKey.MatchString(obs.Key.Kind) || (obs.Key.Group != "" && !teamWindowKey.MatchString(obs.Key.Group)) {
			return TeamCapacityReport{}, errors.New("invalid canonical quota window key")
		}
		window := TeamCapacityWindow{
			Group: obs.Key.Group, Kind: obs.Key.Kind, State: obs.State,
			RemainingPercent: obs.Remaining, ExpiresAt: obs.Expires.UTC(),
		}
		if i < len(snap.Windows) {
			if reset := snap.Windows[i].ResetTime; reset != nil && reset.After(snap.FetchedAt) &&
				(snap.Status == model.UsageLive || snap.Status == model.UsageCached || snap.Status == model.UsageRateLimited) {
				value := reset.UTC()
				window.ResetAt = &value
			}
		}
		if window.State == StateUnknown {
			window.RemainingPercent = nil
		}
		report.Windows = append(report.Windows, window)
	}
	return report, nil
}
