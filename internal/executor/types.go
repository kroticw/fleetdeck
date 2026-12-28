package executor

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

var (
	ErrTerminalMismatch    = errors.New("agy reported a different conversation or model")
	ErrTerminalUnconfirmed = errors.New("agy did not confirm the conversation ID; check login and status line support")
	ErrUnavailable         = errors.New("executor unavailable")
	ErrUnsupported         = errors.New("operation not supported by executor")
	ErrStarting            = errors.New("session is starting")
	ErrConflict            = errors.New("executor operation conflicts with current state")
	ErrDeliveryUnknown     = errors.New("message delivery is unknown")
	ErrNotResumable        = errors.New("session cannot be resumed")
)

// Verdict deliberately has an unknown zero value. Absence is not evidence of no.
type Verdict string

const (
	Unknown Verdict = ""
	No      Verdict = "no"
	Yes     Verdict = "yes"
)

func (v Verdict) MarshalJSON() ([]byte, error) {
	switch v {
	case No:
		return []byte(`"no"`), nil
	case Yes:
		return []byte(`"yes"`), nil
	default:
		return []byte(`"unknown"`), nil
	}
}

// UnmarshalJSON reads what MarshalJSON writes; anything else is unknown.
func (v *Verdict) UnmarshalJSON(raw []byte) error {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return err
	}
	switch Verdict(s) {
	case No, Yes:
		*v = Verdict(s)
	default:
		*v = Unknown
	}
	return nil
}

// Metric records what was actually reported and when, without inventing zeroes.
type Metric[T any] struct {
	Value      T         `json:"value"`
	Source     string    `json:"source"`
	ObservedAt time.Time `json:"observedAt"`
}

type Capabilities struct {
	Terminal      bool `json:"terminal"`
	Chat          bool `json:"chat,omitempty"`
	SwitchView    bool `json:"switchView,omitempty"`
	Input         bool `json:"input"`
	Send          bool `json:"send"`
	Steer         bool `json:"steer,omitempty"`
	Queue         bool `json:"queue,omitempty"`
	Images        bool `json:"images,omitempty"`
	Models        bool `json:"models,omitempty"`
	Efforts       bool `json:"efforts,omitempty"`
	SlashCommands bool `json:"slashCommands,omitempty"`
	ToolDiffs     bool `json:"toolDiffs,omitempty"`
	Interrupt     bool `json:"interrupt"`
	Stop          bool `json:"stop"`
	Resume        bool `json:"resume"`
	History       bool `json:"history"`
	Context       bool `json:"context"`
	Limits        bool `json:"limits"`
}

// Session is an executor observation. NativeID is never used to route a request.
type Session struct {
	Effort       string              `json:"effort,omitempty"`
	ModelID      string              `json:"modelId,omitempty"`
	Key          Key                 `json:"key"`
	Executor     ID                  `json:"executor"`
	NativeID     string              `json:"nativeId"`
	Name         string              `json:"name"`
	CWD          string              `json:"cwd"`
	Role         string              `json:"role,omitempty"`
	PID          int                 `json:"pid,omitempty"`
	Lifecycle    string              `json:"lifecycle"`
	Activity     string              `json:"activity"`
	NeedsHuman   Verdict             `json:"needsHuman"`
	Reason       string              `json:"reason,omitempty"`
	ObservedAt   time.Time           `json:"observedAt"`
	Stale        bool                `json:"stale"`
	Capabilities Capabilities        `json:"capabilities"`
	Model        *Metric[string]     `json:"model,omitempty"`
	Context      *Metric[ContextUse] `json:"context,omitempty"`
	Cost         *Metric[float64]    `json:"cost,omitempty"`
	Limits       *Metric[[]Limit]    `json:"limits,omitempty"`
}

// ContextUse is the context a session's last turn filled against its
// model's window, both in tokens.
type ContextUse struct {
	Tokens int64 `json:"tokens"`
	Window int64 `json:"window"`
}

// Limit is one rate-limit window of the account a session runs under. Name
// is the window's length ("5h", "7d") when it has a known one.
type Limit struct {
	Name        string     `json:"name"`
	Minutes     int64      `json:"minutes,omitempty"`
	UsedPercent float64    `json:"usedPercent"`
	ResetsAt    *time.Time `json:"resetsAt,omitempty"`
}

type Role string

const (
	Helper       Role = "helper"
	Worker       Role = "worker"
	Orchestrator Role = "orchestrator"
	Standalone   Role = "standalone"
)

type StartRequest struct {
	Reviewer    bool
	Role        Role
	OperationID string
	Board       string
	Card        string
	CWD         string
	Name        string
}

// Message is one turn. First marks the first message into a session just
// started, which some executors must wait to be able to read.
type Message struct {
	OperationID, Text string
	First             bool
}
type DeliveryState string

const (
	Queued          DeliveryState = "queued"
	Accepted        DeliveryState = "accepted"
	Failed          DeliveryState = "failed"
	DeliveryUnknown DeliveryState = "unknown"
)

type Receipt struct {
	OperationID     string        `json:"operationId"`
	State           DeliveryState `json:"state"`
	NativeMessageID string        `json:"nativeMessageId,omitempty"`
}

type HistoryPage struct {
	Controls *ChatControls `json:"controls,omitempty"`
	Entries  []Entry       `json:"entries"`
	Next     string        `json:"next,omitempty"`
}

type Entry struct {
	ImageCount int                `json:"imageCount,omitempty"`
	ToolSteps  []string           `json:"toolSteps,omitempty"`
	Streaming  bool               `json:"streaming,omitempty"`
	Delivery   string             `json:"delivery,omitempty"`
	Mentions   []string           `json:"mentions,omitempty"`
	Tool       *ToolDetail        `json:"tool,omitempty"`
	Subagent   *SubagentDetail    `json:"subagent,omitempty"`
	TeamMsg    *TeamMessageDetail `json:"teamMessage,omitempty"`
	ID         string             `json:"id"`
	Role       string             `json:"role"`
	Text       string             `json:"text"`
	At         *time.Time         `json:"at,omitempty"`
}

type Said struct {
	Words         string
	Transcript    string
	Name          string
	NoFinalAnswer bool
}

// Terminal is a held view, not the owner of the process. Close detaches the view.
type Terminal interface {
	Read([]byte) (int, error)
	Write([]byte) (int, error)
	Resize(context.Context, int, int) error
	Writable() bool
	Close() error
}

// PendingRequest is what a panel may show of a request a session waits on:
// an approval or a question. Native IDs and raw RPC stay with the executor;
// Token addresses this one delivery and is invalidated by a replay.
type PendingRequest struct {
	Token      string     `json:"token"`
	Kind       string     `json:"kind"`
	Method     string     `json:"method"`
	TurnID     string     `json:"turnId,omitempty"`
	ItemID     string     `json:"itemId,omitempty"`
	ApprovalID string     `json:"approvalId,omitempty"`
	Command    string     `json:"command,omitempty"`
	CWD        string     `json:"cwd,omitempty"`
	Reason     string     `json:"reason,omitempty"`
	GrantRoot  string     `json:"grantRoot,omitempty"`
	Questions  []Question `json:"questions,omitempty"`
}

type Question struct {
	ID                 string   `json:"id"`
	Header             string   `json:"header"`
	Question           string   `json:"question"`
	Options            []string `json:"options,omitempty"`
	OptionDescriptions []string `json:"optionDescriptions,omitempty"`
	IsOther            bool     `json:"isOther,omitempty"`
	IsSecret           bool     `json:"isSecret,omitempty"`
}

// Answer is the panel's explicit reply to one request.
type Answer struct {
	Token    string              `json:"token"`
	Decision string              `json:"decision,omitempty"`
	Answers  map[string][]string `json:"answers,omitempty"`
}
