{{if .Sota}}Multiple-choice only. Internal for execution choices. Owner needs why_owner or owner_action. Never seek secrets or infer consent. Await receipt. End turn if wait=false. Never default external, spending, personal or irreversible actions. Task acceptance/visual checks use task_review(needs_user)+visual_evidence with todo_id. Refuses task-linked output checks.{{else}}Ask multiple-choice questions. decision_scope=internal is for execution choices; its supervisor answers, and unanswered asks grant no authority. Owner decisions need why_owner or owner_action; personal_unlock means the owner acts in their app. Never ask for credentials. Owners may type answers. wait=true (default) holds; new input withdraws and queued input may release after two minutes; wait=false returns now. Receipts survive restart. Wait up to 2h or until deadline; never default outward, spending, personal or irreversible actions. Task acceptance/visual checks use task_review(needs_user)+visual_evidence; linked output-inspection asks are refused.{{template "shared/mcp_language" .}}{{end}}

```json
{
  "type": "object",
  "required": ["questions"],
  "properties": {
    "todo_id": {
      "type": "string"
    },
    "decision_scope": {
      "type": "string",
      "enum": ["internal", "owner"],
      "description": "{{if .Sota}}Who decides.{{else}}Decision rights for this call.{{end}}"
    },
    "why_owner": {
      "type": "string",
      "enum": ["priority", "acceptance", "only_owner_knows", "visible_to_others", "irreversible"],
      "description": "{{if .Sota}}Owner only.{{else}}Owner-only reason; omit for internal.{{end}}"
    },
    "owner_action": {
      "type": "string",
      "enum": ["personal_unlock", "login", "second_factor", "experience_check", "spending"],
      "description": "{{if .Sota}}Owner only. No credentials.{{else}}Owner-only action; omit for internal. No credentials.{{end}}"
    },
    "wait": {
      "type": "boolean",
      "description": "{{if .Sota}}False defers receipt.{{else}}False returns now and sends the receipt here.{{end}}"
    },
    "deadline": {
      "type": "string",
      "description": "{{if .Sota}}Delay or RFC3339, 1m–30d. Set reversible and recommend.{{else}}Duration or RFC 3339, 1 minute–30 days ahead; needs reversible and recommend per question.{{end}}"
    },
    "reversible": {
      "type": "boolean",
      "description": "{{if .Sota}}Defaults need true. False for external sends, deletion, spending, production changes.{{else}}True permits the default; false for deletion, external sends, spending or production changes.{{end}}"
    },
    "context_view": {
      "type": "object",
      "description": "{{if .Sota}}Read-only View (32 KiB max), plain-text fallback. No HTML/input/actions.{{else}}Read-only UI v14 View (≤32 KiB) for tables, metrics, charts or formulas. Include a plain-text fallback and self-contained question. No html, pages, inputs, model or actions.{{end}}",
      "required": ["fallback"],
      "properties": {"fallback": {"type": "string", "minLength": 1, "maxLength": 2000}}
    },
    "questions": {
      "type": "array",
      "minItems": 1,
      "maxItems": 4,
      "items": {
        "type": "object",
        "required": ["question", "options"],
        "properties": {
          "question": {
            "type": "string",
            "description": "{{if eq .Lang "ja"}}1〜2文の見出し。回答のキー。{{else if eq .Lang "en"}}Headline in 1–2 sentences. Used as the answer key.{{else}}用一到两句话写标题，作为答案键。{{end}}"
          },
          "body": {
            "type": "string",
            "maxLength": 16384,
            "description": "{{if eq .Lang "ja"}}複数行の下書きや理由。UTF-8で最大16 KiB、NUL不可。{{else if eq .Lang "en"}}Multiline draft or rationale. Up to 16 KiB UTF-8 without NUL.{{else}}多行草稿或理由。UTF-8 最多 16 KiB，禁用 NUL。{{end}}"
          },
          "body_format": {
            "type": "string",
            "description": "{{if eq .Lang "ja"}}markdown で装飾。その他はプレーンテキスト。{{else if eq .Lang "en"}}Use markdown for formatting. Other values mean plain text.{{else}}用 markdown 排版，其余值按纯文本处理。{{end}}"
          },
          "header": {
            "type": "string",
            "description": "short label, ≤12 chars"
          },
          "multiSelect": {
            "type": "boolean"
          },
          "recommend": {
            "type": "string",
            "description": "{{if .Sota}}Deadline needs option label.{{else}}Recommended option label. Required with deadline.{{end}}"
          },
          "options": {
            "type": "array",
            "minItems": 2,
            "maxItems": 4,
            "items": {
              "type": "object",
              "required": ["label"],
              "properties": {
                "label": {
                  "type": "string"
                },
                "description": {
                  "type": "string"
                }
              }
            }
          }
        }
      }
    }
  }
}
```
