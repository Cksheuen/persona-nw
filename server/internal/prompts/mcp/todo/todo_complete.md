Mark a Persona to-do done when the user says so or asks you to close it. Their own closes at once; a task's, or one agents work on, is confirmed on the phone first (its idle agents stop too; declined: no change). A concern: use concern_report. Your own question's to-do (todo_ask_…): close it once the user answered it in chat or later work overtook it, saying why in your reply.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["id"],
  "properties": {
    "id": {
      "type": "string",
      "description": "the to-do's id (todo_…), as todo_list gives it"
    }
  }
}
```
