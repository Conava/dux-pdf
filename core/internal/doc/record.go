package doc

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
)

const recordVersion = 1

type Action string

const (
	ActionApply Action = "apply"
	ActionUndo  Action = "undo"
	ActionRedo  Action = "redo"
)

type Record struct {
	Action Action
	Op     Operation
}

type recordJSON struct {
	Version int            `json:"v"`
	Action  Action         `json:"action"`
	Type    string         `json:"type,omitempty"`
	Op      jsontext.Value `json:"op,omitzero"`
}

func (r Record) MarshalJSON() ([]byte, error) {
	line := recordJSON{Version: recordVersion, Action: r.Action}
	if r.Op != nil {
		op, err := json.Marshal(r.Op)
		if err != nil {
			return nil, err
		}
		line.Type, line.Op = r.Op.Type(), op
	}
	return json.Marshal(line)
}

func (r *Record) UnmarshalJSON(raw []byte) error {
	var line recordJSON
	if err := json.Unmarshal(raw, &line); err != nil {
		return err
	}
	if line.Version != recordVersion {
		return fmt.Errorf("record has version %d, not %d", line.Version, recordVersion)
	}
	*r = Record{Action: line.Action}
	if line.Action != ActionApply {
		return nil
	}
	if r.Op = newOperation(line.Type); r.Op == nil {
		return fmt.Errorf("unknown operation %q in a record", line.Type)
	}
	return json.Unmarshal(line.Op, r.Op, json.RejectUnknownMembers(true))
}

// With an error it returns the history up to the record that failed.
func Replay(base *State, records []Record) (*History, error) {
	h := NewHistory(base)
	for i, record := range records {
		if err := h.repeat(record); err != nil {
			return h, fmt.Errorf("record %d: %w", i+1, err)
		}
	}
	return h, nil
}

func (h *History) repeat(record Record) error {
	ok := true
	switch record.Action {
	case ActionApply:
		change, err := h.Apply(record.Op)
		if err != nil {
			return err
		}
		for _, id := range change.Created {
			reserveID(id)
		}
	case ActionUndo:
		_, ok = h.Undo()
	case ActionRedo:
		_, ok = h.Redo()
	default:
		return fmt.Errorf("unknown action %q", record.Action)
	}
	if !ok {
		return fmt.Errorf("nothing to %s", record.Action)
	}
	return nil
}
