package coordination

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAdmissionReplayLimitsAndResolution(t *testing.T) {
	now := time.Now()
	in := Admission{OwnerID: "owner", RunID: "run", SourceTaskID: "task", SourceAgent: "agent", TurnID: "turn", Authorized: true, MaxDepth: 2}
	raw := CoordinationRequest{Operation: CoordinationDelegate, Subject: "review", Objective: "check"}
	req, replay, err := Admit(in, raw, now)
	if err != nil || replay || req.Status != CoordinationPending {
		t.Fatalf("admission: %+v %v %v", req, replay, err)
	}
	in.Existing = []CoordinationRequest{req}
	in.TurnCount = MaxRequestsPerTurn
	_, replay, err = Admit(in, raw, now)
	if err != nil || !replay {
		t.Fatal("exact replay should not consume another slot")
	}
	raw.Subject = "different"
	if _, _, err := Admit(in, raw, now); !errors.Is(err, ErrCoordinationLimit) {
		t.Fatal("turn limit ignored")
	}
	in.TurnCount = 0
	in.TargetTaskID = "ancestor"
	in.Ancestors = []string{"ancestor"}
	if _, _, err := Admit(in, raw, now); !errors.Is(err, ErrCoordinationDenied) {
		t.Fatal("cycle accepted")
	}
	resolved, err := Resolve(req, CoordinationResolved, "done", "receipt", true, now)
	if err != nil || resolved.ResolvedAt == nil {
		t.Fatal(err)
	}
	if _, err := Resolve(resolved, CoordinationFailed, "failed", "", true, now); !errors.Is(err, ErrCoordinationConflict) {
		t.Fatal("terminal state overwritten")
	}
}

func TestAdmissionCanonicalReplay(t *testing.T) {
	now := time.Unix(1700000000, 0)
	in := Admission{OwnerID: "owner", RunID: "run", SourceTaskID: "task", SourceAgent: "agent", TurnID: "turn", Authorized: true, MaxDepth: 2}
	raw := CoordinationRequest{Operation: CoordinationDelegate, Subject: "review", Objective: "check", PreferredRole: "reviewer", PreferredProvider: "codex"}
	padded := raw
	padded.Subject = "  review "
	padded.Objective = "\tcheck\n"
	padded.PreferredRole = " reviewer "
	padded.PreferredProvider = " codex "
	for _, pair := range [][2]CoordinationRequest{{raw, padded}, {padded, raw}} {
		first, replay, err := Admit(in, pair[0], now)
		if err != nil || replay {
			t.Fatalf("initial admission: %v, replay=%v", err, replay)
		}
		snapshot := in
		snapshot.Existing = []CoordinationRequest{first}
		snapshot.TurnCount = MaxRequestsPerTurn
		got, replay, err := Admit(snapshot, pair[1], now.Add(time.Minute))
		if err != nil || !replay || got.ID != first.ID || got.Subject != first.Subject || !got.CreatedAt.Equal(first.CreatedAt) {
			t.Fatalf("canonical replay must preserve persisted request: %+v, replay=%v, err=%v", got, replay, err)
		}
		oversized := pair[1]
		oversized.Subject = strings.Repeat(" ", maxCoordinationSubjectBytes) + "review"
		if _, _, err := Admit(snapshot, oversized, now); err == nil {
			t.Fatal("canonical replay bypassed raw size limit")
		}
		changed := pair[1]
		changed.ID = first.ID
		changed.Objective = "different"
		if _, _, err := Admit(snapshot, changed, now); !errors.Is(err, ErrCoordinationConflict) {
			t.Fatalf("changed payload must conflict: %v", err)
		}
	}
}
