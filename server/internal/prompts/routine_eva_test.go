package prompts

import (
	"strings"
	"testing"
)

// The Eva block carries ready-to-say lines verbatim into the model facts.
func TestRoutineFactsEvaBlock(t *testing.T) {
	got := RenderBriefFacts(BriefFacts{
		Language: "zh-Hans",
		Hours:    24,
		Eva:      []string{"alpha 失败（Build）", "这段时间我记住了 1 条 / 改掉了 0 条 / 忘掉了 0 条"},
	})
	if !strings.Contains(got, "eva（Persona 从本机 eva 核心读到的运行状态与记忆变化") {
		t.Fatalf("eva framing missing:\n%s", got)
	}
	if !strings.Contains(got, "  - alpha 失败（Build）") {
		t.Fatalf("eva line not rendered verbatim:\n%s", got)
	}
	if !strings.Contains(got, "  - 这段时间我记住了 1 条") {
		t.Fatalf("digest line not rendered:\n%s", got)
	}
}

// Empty Eva must render zero bytes from its block so existing goldens stay
// byte-identical.
func TestRoutineFactsEvaEmptyOmitsBlock(t *testing.T) {
	got := RenderBriefFacts(BriefFacts{Language: "zh-Hans", Hours: 24})
	if strings.Contains(got, "Persona 从本机 eva 核心读到") {
		t.Fatalf("empty Eva block must be omitted:\n%s", got)
	}
	if strings.Contains(got, "数字和措辞不要改、不要另编") {
		t.Fatalf("empty Eva block instructions leaked:\n%s", got)
	}
}

// The block must survive in every language the catalogs support; the template
// itself is language-neutral (the lines are already localized).
func TestRoutineFactsEvaBlockAllLangs(t *testing.T) {
	for _, lang := range []string{"zh-Hans", "en", "ja"} {
		got := RenderBriefFacts(BriefFacts{Language: lang, Hours: 24, Eva: []string{"ready line"}})
		if !strings.Contains(got, "ready line") {
			t.Fatalf("%s: eva line missing", lang)
		}
	}
}
