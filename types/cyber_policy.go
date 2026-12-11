package types

// CyberPolicySettings is private administration metadata for a routing group.
type CyberPolicySettings struct {
	Enabled       bool `json:"enabled"`
	BanThreshold  int  `json:"ban_threshold"`
	WindowMinutes int  `json:"window_minutes"`
	NotifyEvery   int  `json:"notify_every"`
	NotifyOnBan   bool `json:"notify_on_ban"`
}
