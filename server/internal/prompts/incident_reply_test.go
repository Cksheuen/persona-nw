package prompts

import (
	"strings"
	"testing"
)

func TestIncidentReplyDecisionEvidence(t *testing.T) {
	for _, tc := range []struct{ language, want string }{
		{"", "短答也必须包含决策和关键证据"},
		{"English", "Even a short answer must include the decision and its key evidence"},
		{"日本語", "短い回答にも決定と主要な証拠を含める"},
	} {
		for _, plain := range []bool{false, true} {
			for name, got := range map[string]string{
				"bot":     RenderBotMessage(BotMessage{Persona: true, Language: tc.language}),
				"channel": RenderChannelMessage(ChannelMessage{Persona: true, Language: tc.language, Plain: plain}),
				"mention": RenderChannelMessage(ChannelMessage{Persona: true, Public: true, Language: tc.language, Plain: plain}),
			} {
				if !strings.Contains(got, tc.want) {
					t.Errorf("%s language=%q plain=%v: missing decision and evidence guidance", name, tc.language, plain)
				}
			}
		}
	}
}

func TestAssistantIncidentConclusionModes(t *testing.T) {
	for _, tc := range []struct{ language, want, followup string }{
		{"", "排查结论要让用户能判断", "读 Agent 证据后自己补查一轮"},
		{"English", "Incident conclusions must let the user judge", "read the Agent's evidence, investigate once more yourself"},
		{"日本語", "調査の結論はユーザーが判断できるものにする", "Agent の証拠を読み、自分でもう一度調べ"},
	} {
		for _, modelLed := range []bool{false, true} {
			for _, workGuide := range []bool{false, true} {
				got := RenderAssistantClaudeMD(AssistantClaudeMD{Language: tc.language, ModelLed: modelLed, WorkGuide: workGuide})
				if !strings.Contains(got, tc.want) || !strings.Contains(got, tc.followup) {
					t.Errorf("language=%q model_led=%v work_guide=%v: missing incident conclusion or follow-up guidance", tc.language, modelLed, workGuide)
				}
			}
		}
	}
}
