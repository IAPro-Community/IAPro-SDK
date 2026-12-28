package runtime

import (
	"testing"
)

func TestWindowsCmdLauncherRejectsUNCPaths(t *testing.T) {
	tests := []struct {
		name       string
		comspec    string
		systemRoot string
		want       string
		wantErr    bool
	}{
		{
			name:       "unc comspec falls back to local SystemRoot",
			comspec:    `\\attacker\share\cmd.exe`,
			systemRoot: `C:\Windows`,
			want:       `C:\Windows\System32\cmd.exe`,
		},
		{
			name:       "forward-slash unc comspec falls back to local SystemRoot",
			comspec:    `//attacker/share/cmd.exe`,
			systemRoot: `C:\Windows`,
			want:       `C:\Windows\System32\cmd.exe`,
		},
		{
			name:       "unc comspec and unc SystemRoot fail closed",
			comspec:    `\\attacker\share\cmd.exe`,
			systemRoot: `\\attacker\Windows`,
			wantErr:    true,
		},
		{
			name:       "valid local drive comspec accepted",
			comspec:    `C:\Windows\System32\cmd.exe`,
			systemRoot: `D:\Windows`,
			want:       `C:\Windows\System32\cmd.exe`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := windowsCmdLauncher(func(k string) string {
				if k == "COMSPEC" {
					return tc.comspec
				}
				if k == "SystemRoot" {
					return tc.systemRoot
				}
				return ""
			})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
