<persona-agent-notes>
{{if eq .Lang "zh-Hans"}}以下是所有者发布的工作规矩，优先于任务说明，低于所有者的明确决定和授权。不确定时，先停下来询问。
{{else if eq .Lang "ja"}}以下はオーナーが公開した作業ルールです。タスクの説明より優先し、オーナーの明示的な決定と承認に従ってください。判断に迷ったら作業を止めて確認してください。
{{else}}These are the owner's working rules. They take precedence over the task brief and yield to the owner's explicit decisions and approvals. If unsure, stop and ask.
{{end}}{{range .Full}}
### {{.Path}}

{{.Text}}
{{end}}{{if .Index}}
{{if eq .Lang "zh-Hans"}}其他工作规矩（用 kb_agent_read 按路径读取）：
{{else if eq .Lang "ja"}}その他の作業ルール（kb_agent_read にパスを渡して読む）：
{{else}}Other working rules (pass the path to kb_agent_read):
{{end}}{{range .Index}}- {{.Path}} — {{.Title}}
{{end}}{{end}}{{if .Omitted}}{{if eq .Lang "zh-Hans"}}有 {{.Omitted}} 篇规矩因预算限制仅列在索引中。
{{else if eq .Lang "ja"}}予算の上限により {{.Omitted}} 件のルールは索引にのみ掲載しています。
{{else}}{{.Omitted}} {{if eq .Omitted 1}}note{{else}}notes{{end}} not carried in full due to the size limit.
{{end}}{{end}}</persona-agent-notes>
