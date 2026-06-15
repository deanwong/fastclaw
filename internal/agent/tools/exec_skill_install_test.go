package tools

import "testing"

func TestDetectsNpxGlobalSkillInstall(t *testing.T) {
	tests := []struct {
		command string
		want    bool
	}{
		{command: "npx skills add owner/repo@foo -g -y", want: true},
		{command: "npx skills add owner/repo@foo --global -y", want: true},
		{command: "npx skills add owner/repo@foo -gy", want: true},
		{command: "npx skills add owner/repo@foo -yg", want: true},
		{command: "npx skills find pdf", want: false},
		{command: "npx skills add owner/repo@foo -y", want: false},
		{command: "npm exec skills add owner/repo@foo -g -y", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.command, func(t *testing.T) {
			if got := isNpxGlobalSkillInstall(tt.command); got != tt.want {
				t.Fatalf("isNpxGlobalSkillInstall = %v, want %v", got, tt.want)
			}
		})
	}
}
