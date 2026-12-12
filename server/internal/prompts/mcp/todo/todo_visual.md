Refresh your assigned todo's UI v14 canvas only at meaningful progress, blockers or verification. First call `todo_decisions`; compose from its current todo fields, decisions, blockers, observations and exact `material_revision` as `expected_hash`. Never pair older facts with a last-second token: after any change, recompose from a fresh read; the server rejects stale tokens. It derives todo/provenance/source revision. summary is mandatory for text_only/legacy; in text_only do not generate. Returns {todo_id, stale, updated_at} or the real error.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["view", "summary", "expected_hash"],
  "properties": {
    "todo_id": {"type": "string", "description": "Optional assertion of your currently assigned todo; any other todo is refused."},
    "expected_hash": {"type": "string", "minLength": 1, "description": "The exact material_revision of the todo_decisions read behind this view; a stale one is rejected."},
    "view": {
      "type": "object",
      "description": "UI v14 View <=32 KiB: sections contain items of typed components; no canvas wrapper. rows only in a table. type=text requires text (string or $expr object). Minimal: {\"sections\":[{\"items\":[{\"type\":\"text\",\"text\":\"Done\"}]}]}. No html/pages/secrets/image refs/controls.",
      "required": ["sections"],
      "properties": {
        "sections": {"type": "array", "items": {"type": "object", "required": ["items"], "properties": {
          "items": {"type": "array", "minItems": 1, "items": {"type": "object", "required": ["type"], "properties": {
            "type": {"type": "string"},
            "text": {"type": ["string", "object"], "description": "Required for type=text: non-empty text or a BindableString $expr object."}
          }}}
        }}}
      }
    },
    "summary": {"type": "string", "minLength": 1, "description": "Current plain-text conclusion and next step; text_only shows it."}
  }
}
```
