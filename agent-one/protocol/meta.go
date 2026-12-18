package protocol

// Meta is the ACP _meta extension bag carried on session updates. Agent-one
// keeps its own fields under the "agent-one" key; other implementations may
// add their own namespaces alongside it.
type Meta struct {
	AgentOne *AgentOneMeta `json:"agent-one,omitempty"`
}

// AgentOneMeta carries the fields agent-one needs beyond the ACP session
// update shape: which message and block a chunk belongs to, the detailed tool
// category, and the incremental payloads ACP models as replacements.
type AgentOneMeta struct {
	MessageID        string   `json:"message_id,omitempty"`
	BlockIndex       *int     `json:"block_index,omitempty"`
	ParentToolUseID  *string  `json:"parent_tool_use_id,omitempty"`
	ClientMessageID  *string  `json:"client_message_id,omitempty"`
	ToolKind         ToolKind `json:"tool_kind,omitempty"`
	PartialJSONDelta string   `json:"partial_json_delta,omitempty"`
	OutputDelta      string   `json:"output_delta,omitempty"`
}

// One returns the agent-one namespace, never nil so callers can read fields
// from updates produced by another ACP agent without checking every step.
func (m *Meta) One() *AgentOneMeta {
	if m != nil && m.AgentOne != nil {
		return m.AgentOne
	}
	return &AgentOneMeta{}
}

func agentOneMeta(meta AgentOneMeta) *Meta {
	return &Meta{AgentOne: &meta}
}
