// SPDX-License-Identifier: MIT
// Derived from IAPro Nexus; see NOTICE.

package coordination

import (
	"fmt"
	"strings"
)

func isCoordinationTemplatePlaceholder(value string) bool {
	normalized := strings.ToLower(strings.TrimSpace(value))
	switch normalized {
	case "concise question or exact memory key", "what is needed", "your question", "placeholder", "todo", "tbd":
		return true
	}
	return (strings.HasPrefix(normalized, "<") && strings.HasSuffix(normalized, ">")) ||
		(strings.HasPrefix(normalized, "{{") && strings.HasSuffix(normalized, "}}"))
}

// ValidateConcreteRequest validates the envelope and rejects unresolved template
// placeholders in semantic fields. Hosts opt in at their admission boundary;
// persisted legacy envelopes retain the existing structural validation contract.
func ValidateConcreteRequest(req CoordinationRequest) error {
	if err := ValidateCoordinationRequest(req); err != nil {
		return err
	}
	for name, value := range map[string]string{
		"subject":            req.Subject,
		"objective":          req.Objective,
		"preferred_role":     req.PreferredRole,
		"preferred_provider": req.PreferredProvider,
	} {
		if isCoordinationTemplatePlaceholder(value) {
			return fmt.Errorf("coordination %s must contain a concrete value, not a template placeholder", name)
		}
	}
	for name, values := range map[string][]string{
		"required_capabilities": req.RequiredCapabilities,
		"artifact_refs":         req.ArtifactRefs,
	} {
		for _, value := range values {
			if isCoordinationTemplatePlaceholder(value) {
				return fmt.Errorf("coordination %s must contain concrete values, not template placeholders", name)
			}
		}
	}
	return nil
}
