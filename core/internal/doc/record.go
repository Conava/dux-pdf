package doc

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"slices"
)

// Version 1 had no dashes and callouts, version 2 no copies of pages, version 3 no replies, version 4 no filled fields,
// version 5 no redaction, version 6 no bends, endings and clouds of text boxes, version 7 no black boxes that differ from
// their areas. Their records are read as they are.
const recordVersion = 8

type Action string

const (
	ActionApply Action = "apply"
	ActionUndo  Action = "undo"
	ActionRedo  Action = "redo"
	ActionSaved Action = "saved"
)

type Record struct {
	Action Action
	Op     Operation
	Rev    int // of the history, which state was saved
}

type recordJSON struct {
	Version int            `json:"v"`
	Action  Action         `json:"action"`
	Type    string         `json:"type,omitempty"`
	Op      jsontext.Value `json:"op,omitzero"`
	Rev     int            `json:"rev,omitzero"`
}

func (r Record) MarshalJSON() ([]byte, error) {
	line := recordJSON{Version: recordVersion, Action: r.Action, Rev: r.Rev}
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
	if err := json.Unmarshal(raw, &line, json.RejectUnknownMembers(true)); err != nil {
		return err
	}
	if line.Version < 1 || line.Version > recordVersion {
		return fmt.Errorf("record has version %d, not 1 to %d", line.Version, recordVersion)
	}
	*r = Record{Action: line.Action, Rev: line.Rev}
	if line.Action != ActionApply {
		return nil
	}
	if r.Op = newOperation(line.Type); r.Op == nil {
		return fmt.Errorf("unknown operation %q in a record", line.Type)
	}
	return json.Unmarshal(line.Op, r.Op, json.RejectUnknownMembers(true))
}

// With an error it returns the history up to the record that failed, or up to where ctx ended.
func Replay(ctx context.Context, base *State, records []Record) (*History, error) {
	h := NewHistory(base)
	// A save takes the place of the one before it, so only the state of the last one is kept.
	last, saved := lastSave(records), (*State)(nil)
	for i, record := range records {
		if err := ctx.Err(); err != nil {
			return h, err
		}
		if last >= 0 && h.Rev() == records[last].Rev {
			saved = h.State()
		}
		if err := h.repeat(record); err != nil {
			return h, fmt.Errorf("record %d: %w", i+1, err)
		}
		if i == last {
			h.MarkSaved(saved)
		}
	}
	return h, nil
}

func lastSave(records []Record) int {
	for i, record := range slices.Backward(records) {
		if record.Action == ActionSaved {
			return i
		}
	}
	return -1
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
	case ActionSaved:
		if record.Rev < 0 || record.Rev > h.Rev() {
			return fmt.Errorf("revision %d was saved, but the last one is %d", record.Rev, h.Rev())
		}
	default:
		return fmt.Errorf("unknown action %q", record.Action)
	}
	if !ok {
		return fmt.Errorf("nothing to %s", record.Action)
	}
	return nil
}
