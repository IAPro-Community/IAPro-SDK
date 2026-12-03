package gitops

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ProjectPolicy is host-supplied configuration, not repository-provided
// authority. The host must select and persist the trusted policy revision.
type ProjectPolicy struct {
	ProtectedRefs       []string
	AllowedBranchPrefix []string
	ConventionalCommits bool
	RequireIssue        bool
	MaxSubjectBytes     int
	RequireSecretReview bool
}

type PolicyOperation string

const (
	PolicyCreateBranch PolicyOperation = "create_branch"
	PolicyCommit       PolicyOperation = "commit"
	PolicyPush         PolicyOperation = "push"
	PolicyIntegrate    PolicyOperation = "integrate"
)

type PolicyInput struct {
	Operation           PolicyOperation
	TargetRef           string
	Message             string
	Issue               string
	Observed            bool
	ActiveWorkspace     bool
	Changes             []Change
	SecretReviewPassed  bool
	ReviewedFingerprint string
	CurrentFingerprint  string
}

// EvaluatePolicy is a deterministic preflight, not an admission grant.
// ProtectedRefs are exact full refs; prefixes are literal, not glob patterns.
// Unknown observation, stale review and invalid configuration fail closed.
func EvaluatePolicy(policy ProjectPolicy, input PolicyInput) ReviewGate {
	protected := false
	for _, ref := range policy.ProtectedRefs {
		if ref == input.TargetRef {
			protected = true
		}
	}
	gate := AssessReview(input.Changes, input.Observed, input.ActiveWorkspace, protected)
	reasons := gate.Reasons
	add := func(reason string) {
		for _, existing := range reasons {
			if existing == reason {
				return
			}
		}
		reasons = append(reasons, reason)
	}
	if !strings.HasPrefix(input.TargetRef, "refs/heads/") || input.TargetRef == "refs/heads/" ||
		!utf8.ValidString(input.TargetRef) || strings.ContainsAny(input.TargetRef, "\x00\r\n\t ") ||
		policy.MaxSubjectBytes < 0 || policy.MaxSubjectBytes > 1024 {
		add("invalid_policy_input")
	}
	for _, ref := range policy.ProtectedRefs {
		if !strings.HasPrefix(ref, "refs/heads/") || ref == "refs/heads/" || strings.ContainsAny(ref, "\x00\r\n\t ") {
			add("invalid_policy_input")
		}
	}
	switch input.Operation {
	case PolicyCreateBranch:
		if len(policy.AllowedBranchPrefix) != 0 {
			allowed := false
			for _, prefix := range policy.AllowedBranchPrefix {
				if prefix == "" || !strings.HasSuffix(prefix, "/") || strings.ContainsAny(prefix, "\x00\r\n\t ") {
					add("invalid_policy_input")
					continue
				}
				if strings.HasPrefix(strings.TrimPrefix(input.TargetRef, "refs/heads/"), prefix) {
					allowed = true
				}
			}
			if !allowed {
				add("branch_prefix_denied")
			}
		}
	case PolicyCommit:
		subject, _, _ := strings.Cut(input.Message, "\n")
		max := policy.MaxSubjectBytes
		if max == 0 {
			max = 120
		}
		if strings.TrimSpace(subject) != subject || subject == "" || len(subject) > max ||
			!utf8.ValidString(input.Message) || strings.ContainsRune(input.Message, 0) ||
			strings.IndexFunc(subject, unicode.IsControl) >= 0 {
			add("invalid_commit_subject")
		}
		if policy.ConventionalCommits && !conventionalSubject.MatchString(subject) {
			add("commit_convention")
		}
		if policy.RequireIssue && (strings.TrimSpace(input.Issue) == "" || !strings.Contains(input.Message, input.Issue)) {
			add("issue_required")
		}
		fallthrough
	case PolicyPush, PolicyIntegrate:
		if policy.RequireSecretReview && (!input.SecretReviewPassed ||
			!validFingerprint(input.CurrentFingerprint) || input.ReviewedFingerprint != input.CurrentFingerprint) {
			add("secret_review_required")
		}
	default:
		add("unsupported_operation")
	}
	return ReviewGate{Allowed: len(reasons) == 0, Reasons: reasons}
}

// SecretHint never returns a matching credential or its source line.
type SecretHint struct {
	Rule string `json:"rule"`
	Line int    `json:"line"`
}

type SecretReview struct {
	Complete bool         `json:"complete"`
	Hints    []SecretHint `json:"hints"`
}

var secretRules = []struct {
	id      string
	pattern *regexp.Regexp
}{
	{"private_key", regexp.MustCompile(`-----BEGIN ([A-Z0-9 ]+ )?PRIVATE KEY-----`)},
	{"github_token", regexp.MustCompile(`\b(gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,})\b`)},
	{"aws_access_key_id", regexp.MustCompile(`\b(AKIA|ASIA)[A-Z0-9]{16}\b`)},
	{"credential_assignment", regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|client[_-]?secret|password)\s*[:=]\s*["'][^"'\s]{12,}["']`)},
}

// ScanAddedSecrets is a bounded local heuristic for added patch lines.
// It never logs or returns secrets. A clean result is not a security
// certification: binary content, encoded secrets and unknown formats require
// independent scanning. Complete means only that the supplied patch was
// fully processed by these rules.
func ScanAddedSecrets(patch string) SecretReview {
	result := SecretReview{Hints: make([]SecretHint, 0)}
	if patch == "" || len(patch) > maxOutput || !utf8.ValidString(patch) || strings.ContainsRune(patch, 0) {
		return result
	}
	result.Complete = true
	for i, line := range strings.Split(patch, "\n") {
		if line == "GIT binary patch" || strings.HasPrefix(line, "Binary files ") {
			result.Complete = false
		}
		if !strings.HasPrefix(line, "+") || strings.HasPrefix(line, "+++ ") {
			continue
		}
		for _, rule := range secretRules {
			if rule.pattern.MatchString(line[1:]) {
				result.Hints = append(result.Hints, SecretHint{Rule: rule.id, Line: i + 1})
				if len(result.Hints) >= 100 {
					result.Complete = false
					return result
				}
			}
		}
	}
	return result
}
