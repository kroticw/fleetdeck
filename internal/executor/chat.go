package executor

import "time"

// ChatAction is accepted only from the window owning the managed dialogue.
type ChatAction struct {
	ClientID   string      `json:"clientId,omitempty"`
	Text       string      `json:"text,omitempty"`
	Model      string      `json:"model,omitempty"`
	Effort     string      `json:"effort,omitempty"`
	Permission string      `json:"permission,omitempty"`
	Mode       string      `json:"mode,omitempty"`
	Target     string      `json:"target,omitempty"`
	Mentions   []string    `json:"mentions,omitempty"`
	Images     []ChatImage `json:"images,omitempty"`
	Interrupt  bool        `json:"interrupt,omitempty"`
}

type ChatImage struct {
	MIME string `json:"mimeType"`
	Data []byte `json:"data"`
}

type ChatModel struct {
	ModelID       string   `json:"modelId"`
	Name          string   `json:"name"`
	Description   string   `json:"description,omitempty"`
	Efforts       []string `json:"efforts,omitempty"`
	DefaultEffort string   `json:"defaultEffort,omitempty"`
}

type ChatCommandInput struct {
	Hint string `json:"hint"`
}

type ChatCommand struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Local       string            `json:"local,omitempty"`
	Input       *ChatCommandInput `json:"input,omitempty"`
}

type MCPServerInfo struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Tools  int    `json:"tools,omitempty"`
}

type SessionMeta struct {
	NativeID             string          `json:"nativeId,omitempty"`
	CWD                  string          `json:"cwd,omitempty"`
	GitBranch            string          `json:"gitBranch,omitempty"`
	ContextTokens        int64           `json:"contextTokens,omitempty"`
	ContextWindow        int64           `json:"contextWindow,omitempty"`
	ContextPercent       int             `json:"contextPercent,omitempty"`
	CostUSD              *float64        `json:"costUsd,omitempty"`
	Sandbox              string          `json:"sandbox,omitempty"`
	PermissionMode       string          `json:"permissionMode,omitempty"`
	AvailablePermissions []string        `json:"availablePermissions,omitempty"`
	MCPServers           []MCPServerInfo `json:"mcpServers,omitempty"`
}

type QueuedItem struct {
	ID         string    `json:"id"`
	Text       string    `json:"text"`
	Target     string    `json:"target,omitempty"`
	Mentions   []string  `json:"mentions,omitempty"`
	ImageCount int       `json:"imageCount,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
}

type ChatControls struct {
	HistoryWarning string        `json:"historyWarning,omitempty"`
	Model          string        `json:"model"`
	Effort         string        `json:"effort,omitempty"`
	Efforts        []string      `json:"efforts,omitempty"`
	Models         []ChatModel   `json:"models"`
	Commands       []ChatCommand `json:"commands"`
	Images         bool          `json:"images"`
	Working        bool          `json:"working"`
	Changing       bool          `json:"changing"`
	Started        int64         `json:"started,omitempty"`
	ViewMode       string        `json:"viewMode,omitempty"`
	CanSwitchView  bool          `json:"canSwitchView,omitempty"`
	CanInterrupt   bool          `json:"canInterrupt,omitempty"`
	CanSteer       bool          `json:"canSteer,omitempty"`
	CanQueue       bool          `json:"canQueue,omitempty"`
	QueuePaused    bool          `json:"queuePaused,omitempty"`
	Queue          []QueuedItem  `json:"queue,omitempty"`
	Session        *SessionMeta  `json:"session,omitempty"`
}

type ToolDetail struct {
	Category      string `json:"category"`
	Name          string `json:"name,omitempty"`
	Target        string `json:"target,omitempty"`
	Status        string `json:"status"`
	DurationMs    int64  `json:"durationMs,omitempty"`
	Additions     int    `json:"additions,omitempty"`
	Deletions     int    `json:"deletions,omitempty"`
	Diff          string `json:"diff,omitempty"`
	DiffTruncated bool   `json:"diffTruncated,omitempty"`
	ErrorTail     string `json:"errorTail,omitempty"`
	HasFullOutput bool   `json:"hasFullOutput,omitempty"`
}

type SubagentDetail struct {
	JobID     string `json:"jobId"`
	Handle    string `json:"handle"`
	Provider  string `json:"provider"`
	Role      string `json:"role"`
	Session   string `json:"session,omitempty"`
	Model     string `json:"model,omitempty"`
	State     string `json:"state"`
	Worktree  string `json:"worktree,omitempty"`
	Additions int    `json:"additions,omitempty"`
	Deletions int    `json:"deletions,omitempty"`
	Summary   string `json:"summary,omitempty"`
}

type TeamMessageDetail struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind,omitempty"`
}
