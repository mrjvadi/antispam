package ruledsl

import (
	"encoding/json"
	"fmt"
)

// NodeKind discriminates Node's tagged union.
type NodeKind int

const (
	NodeCondition NodeKind = iota
	NodeAll
	NodeAny
	NodeNot
)

// Node is plan 009 §7.3's boolean-tree type: exactly `all`/`any`/`not`
// composition over leaf Conditions — never an arbitrary expression. A JSON
// object matching more than one shape, or none of them, is a parse error,
// not a best-effort guess.
type Node struct {
	Kind      NodeKind
	Children  []Node // NodeAll / NodeAny
	Child     *Node  // NodeNot
	Condition Condition
}

// nodeShape mirrors every possible key a Node's JSON object can carry —
// used only to detect which single shape is present before doing the real
// per-kind unmarshal.
type nodeShape struct {
	All   *[]json.RawMessage `json:"all"`
	Any   *[]json.RawMessage `json:"any"`
	Not   *json.RawMessage   `json:"not"`
	Field *string            `json:"field"`
	Op    *string            `json:"op"`
	Value json.RawMessage    `json:"value"`
}

func (n *Node) UnmarshalJSON(b []byte) error {
	var shape nodeShape
	if err := json.Unmarshal(b, &shape); err != nil {
		return fmt.Errorf("ruledsl: node is not a JSON object: %w", err)
	}

	present := 0
	if shape.All != nil {
		present++
	}
	if shape.Any != nil {
		present++
	}
	if shape.Not != nil {
		present++
	}
	isLeaf := shape.Field != nil || shape.Op != nil
	if isLeaf {
		present++
	}

	if present == 0 {
		return fmt.Errorf("ruledsl: node has none of all/any/not/field+op — not a recognized shape")
	}
	if present > 1 {
		return fmt.Errorf("ruledsl: node mixes more than one of all/any/not/field+op in the same object — ambiguous")
	}

	switch {
	case shape.All != nil:
		children, err := unmarshalNodes(*shape.All)
		if err != nil {
			return fmt.Errorf("ruledsl: \"all\": %w", err)
		}
		n.Kind = NodeAll
		n.Children = children
		return nil

	case shape.Any != nil:
		children, err := unmarshalNodes(*shape.Any)
		if err != nil {
			return fmt.Errorf("ruledsl: \"any\": %w", err)
		}
		n.Kind = NodeAny
		n.Children = children
		return nil

	case shape.Not != nil:
		var child Node
		if err := json.Unmarshal(*shape.Not, &child); err != nil {
			return fmt.Errorf("ruledsl: \"not\": %w", err)
		}
		n.Kind = NodeNot
		n.Child = &child
		return nil

	default: // leaf condition
		if shape.Field == nil || shape.Op == nil {
			return fmt.Errorf("ruledsl: leaf condition requires both \"field\" and \"op\"")
		}
		n.Kind = NodeCondition
		n.Condition = Condition{
			Field: *shape.Field,
			Op:    Op(*shape.Op),
			Value: shape.Value,
		}
		return nil
	}
}

// MarshalJSON is the symmetric counterpart to UnmarshalJSON — without it,
// json.Marshal would fall back to Node's default struct encoding
// (`{"Kind":0,"Children":null,...}`), a completely different shape its own
// UnmarshalJSON can't read back. This matters beyond in-memory
// round-tripping: shared/rulesnapshot caches compiled rule sources by
// marshaling []Doc (which embeds Node) into Redis and later unmarshaling
// them back — a silent asymmetry here would corrupt every cached snapshot.
func (n Node) MarshalJSON() ([]byte, error) {
	switch n.Kind {
	case NodeAll:
		return json.Marshal(struct {
			All []Node `json:"all"`
		}{n.Children})
	case NodeAny:
		return json.Marshal(struct {
			Any []Node `json:"any"`
		}{n.Children})
	case NodeNot:
		return json.Marshal(struct {
			Not *Node `json:"not"`
		}{n.Child})
	default: // NodeCondition
		return json.Marshal(struct {
			Field string          `json:"field"`
			Op    Op              `json:"op"`
			Value json.RawMessage `json:"value"`
		}{n.Condition.Field, n.Condition.Op, n.Condition.Value})
	}
}

func unmarshalNodes(raw []json.RawMessage) ([]Node, error) {
	nodes := make([]Node, len(raw))
	for i, r := range raw {
		if err := json.Unmarshal(r, &nodes[i]); err != nil {
			return nil, fmt.Errorf("index %d: %w", i, err)
		}
	}
	return nodes, nil
}
