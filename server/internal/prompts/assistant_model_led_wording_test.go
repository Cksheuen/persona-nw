package prompts

import (
	"strings"
	"testing"
)

// The ModelLed task_plan line keeps the owner's "development" wording in every language; a port once dropped the
// three substitutions, so pin the restored phrases and their pre-fix wording here.
func TestModelLedTaskPlanDevelopmentWording(t *testing.T) {
	for _, tc := range []struct {
		name     string
		language string
		want     string
		old      string
	}{
		{"ja", "日本語", "コード変更や複数手順の開発作業は `task_plan`", "複数手順の作業は `task_plan`"},
		{"en", "English", "Use `task_plan` for code changes and multi-step development.", "multi-step work. Choose"},
		{"zh", "", "多步开发优先用 `task_plan`", "多步开发或排障优先用 `task_plan`"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := RenderAssistantClaudeMD(AssistantClaudeMD{Language: tc.language, ModelLed: true})
			if !strings.Contains(got, tc.want) {
				t.Errorf("ModelLed %s missing restored wording %q", tc.name, tc.want)
			}
			if strings.Contains(got, tc.old) {
				t.Errorf("ModelLed %s still contains dropped wording %q", tc.name, tc.old)
			}
		})
	}
}
