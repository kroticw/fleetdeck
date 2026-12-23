package executor

// ChatAction is accepted only from the window owning the managed dialogue.
type ChatAction struct {
	ClientID  string      `json:"clientId,omitempty"`
	Text      string      `json:"text,omitempty"`
	Model     string      `json:"model,omitempty"`
	Images    []ChatImage `json:"images,omitempty"`
	Interrupt bool        `json:"interrupt,omitempty"`
}
type ChatImage struct {
	MIME string `json:"mimeType"`
	Data []byte `json:"data"`
}
type ChatModel struct {
	ModelID string `json:"modelId"`
	Name    string `json:"name"`
}
type ChatCommand struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Input       *struct {
		Hint string `json:"hint"`
	} `json:"input,omitempty"`
}
type ChatControls struct {
	Terminal        bool          `json:"terminal,omitempty"`
	CanOpenTerminal bool          `json:"canOpenTerminal,omitempty"`
	Model           string        `json:"model"`
	Models          []ChatModel   `json:"models"`
	Commands        []ChatCommand `json:"commands"`
	Images          bool          `json:"images"`
	Working         bool          `json:"working"`
	Changing        bool          `json:"changing"`
	Started         int64         `json:"started,omitempty"`
}
