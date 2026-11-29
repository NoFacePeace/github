package protocol

// Secrets 是 Server 返回给 Runner 的执行凭证。
type Secrets struct {
	ProviderAPIKey string `json:"provider_api_key,omitempty"`
	CodexAuthJSON  string `json:"codex_auth_json,omitempty"`
}
