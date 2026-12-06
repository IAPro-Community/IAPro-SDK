package coordination

import "testing"

func TestValidateConcreteRequest(t *testing.T) {
	base := CoordinationRequest{
		ID: "coord_1", RunID: "run_1", SourcePackageID: "step_1",
		Operation: CoordinationNeedInfo, Subject: "specific auth endpoint behavior",
		Objective: "inspect the route and report its evidence", Status: CoordinationPending,
	}
	if err := ValidateConcreteRequest(base); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		edit func(*CoordinationRequest)
	}{
		{"subject", func(r *CoordinationRequest) { r.Subject = "concise question or exact memory key" }},
		{"objective", func(r *CoordinationRequest) { r.Objective = "what is needed" }},
		{"role", func(r *CoordinationRequest) { r.PreferredRole = "  TODO  " }},
		{"provider", func(r *CoordinationRequest) { r.PreferredProvider = "<provider>" }},
		{"capability", func(r *CoordinationRequest) { r.RequiredCapabilities = []string{"read", "{{capability}}"} }},
		{"artifact", func(r *CoordinationRequest) { r.ArtifactRefs = []string{"TBD"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := base
			tc.edit(&req)
			if err := ValidateCoordinationRequest(req); err != nil {
				t.Fatalf("structural validation changed: %v", err)
			}
			if err := ValidateConcreteRequest(req); err == nil {
				t.Fatal("template placeholder accepted")
			}
		})
	}
	base.ID = ""
	if err := ValidateConcreteRequest(base); err == nil {
		t.Fatal("structurally invalid request accepted")
	}
}

func TestValidateConcreteRequestAllowsLiteralReferences(t *testing.T) {
	req := CoordinationRequest{
		ID: "coord_2", RunID: "run_1", SourcePackageID: "step_1",
		Operation: CoordinationNeedInfo, Subject: "review TODO comments",
		ArtifactRefs: []string{"src/todo.go"}, Status: CoordinationPending,
	}
	if err := ValidateConcreteRequest(req); err != nil {
		t.Fatal(err)
	}
}
