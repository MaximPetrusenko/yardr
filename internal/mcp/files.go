package mcp

import (
	"bytes"
	"encoding/json"
)

// FileTools returns the replacements for the three text tools the edge
// offers with attachments when a client declares upload support. The
// local server always uses Tools.
func FileTools() []ToolDef {
	var tools []ToolDef
	for _, tool := range Tools() {
		switch tool.Name {
		case ToolAskForSomething, ToolAddNote, ToolReplyToMail:
			tool.InputSchema = inputWithFiles(tool.InputSchema)
			tools = append(tools, tool)
		}
	}
	return tools
}

// The schemas are literals in this package. A malformed one is a bug in
// the contract and must stop the export.
func inputWithFiles(input json.RawMessage) json.RawMessage {
	var object map[string]any
	dec := json.NewDecoder(bytes.NewReader(input))
	dec.UseNumber()
	if err := dec.Decode(&object); err != nil {
		panic(err)
	}
	object["properties"].(map[string]any)["files"] = schema(filesSchema)
	out, err := json.Marshal(object)
	if err != nil {
		panic(err)
	}
	return out
}

// The edge takes the bytes out of band. The yard sets the size limit,
// so the shared x-mcp-file descriptor cannot name one.
const filesSchema = `{
	"type": "array",
	"description": "Files to attach are optional. You can send the words alone.",
	"items": {
		"type": "object",
		"x-mcp-file": {},
		"properties": {
			"id": {"type": "string", "minLength": 1, "maxLength": 128, "description": "an identifier unique to this file within the call"},
			"name": {"type": "string"},
			"mimeType": {"type": "string", "description": "the file's MIME type, or application/octet-stream if unknown"},
			"size": {"type": "integer", "minimum": 0, "description": "the number of decoded bytes"},
			"digest": {
				"type": "object",
				"properties": {
					"algorithm": {"const": "sha-256"},
					"value": {"type": "string", "pattern": "^[A-Za-z0-9_-]{43}$", "description": "the SHA-256 digest of the file bytes in unpadded base64url"}
				},
				"required": ["algorithm", "value"]
			}
		},
		"required": ["id", "mimeType", "size", "digest"],
		"additionalProperties": false
	}
}`
