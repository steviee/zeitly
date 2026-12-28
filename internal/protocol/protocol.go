// Package protocol holds the JSON types that agent and server exchange.
//
// Everything here is wire format: field names, event kinds, part names and
// states are language-neutral codes. Each side renders them in its own UI
// language.
package protocol

// Account is a Linux user account on a device.
type Account struct {
	UID      int    `json:"uid"`
	Username string `json:"username"`
	Shell    string `json:"shell"`
}

// MinuteReport reports one used minute of an account.
type MinuteReport struct {
	UID    int               `json:"uid"`
	Minute int64             `json:"minute"` // Unix seconds, rounded down to the minute
	Apps   map[string]string `json:"apps"`   // app key → display name
}

// Event kinds.
const (
	EventNetDown        = "net_down"
	EventNetUp          = "net_up"
	EventLocked         = "locked"
	EventTerminated     = "terminated"
	EventRepaired       = "repaired"
	EventReconcileError = "reconcile_error"
	EventClockSkew      = "clock_skew"
	EventAgentError     = "agent_error"
	// A message was on screen the first time, or the kid clicked "Read".
	// Data: message_id, uid.
	EventMessageShown = "message_shown"
	EventMessageAck   = "message_ack"
)

// Event is something that happened on a device. Data carries the details
// as key/value pairs (for example duration_s, reason, part, detail).
type Event struct {
	ID   string            `json:"id"`
	Kind string            `json:"kind"`
	At   int64             `json:"at"`
	Data map[string]string `json:"data,omitempty"`
}

// States of a desired-state part.
const (
	PartOK       = "ok"
	PartRepaired = "repaired"
	PartRemoved  = "removed"
	PartError    = "error"
)

// PartStatus is the state of one part of the desired state.
type PartStatus struct {
	Part   string `json:"part"`
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
}

// SyncRequest is what the agent sends on every sync.
type SyncRequest struct {
	AgentVersion string `json:"agent_version"`
	Hostname     string `json:"hostname"`
	// Packaged: installed from a package (AUR); the agent does not update
	// itself, pacman does.
	Packaged  bool           `json:"packaged,omitempty"`
	Accounts  []Account      `json:"accounts"`
	Minutes   []MinuteReport `json:"minutes"`
	Events    []Event        `json:"events"`
	Parts     []PartStatus   `json:"parts"`
	ClockUnix int64          `json:"clock_unix"`
}

// AccountRules are the rules for one account, as the server sees them.
type AccountRules struct {
	UID             int    `json:"uid"`
	Managed         bool   `json:"managed"`
	PersonID        int64  `json:"person_id"`
	DailyBudgetMin  *int   `json:"daily_budget_min"` // nil = no limit
	GrantedMin      int    `json:"granted_min"`
	UsedMin         int    `json:"used_min"` // the person's usage today, all devices
	ResetHHMM       string `json:"reset_hhmm"`
	ManualLock      bool   `json:"manual_lock"`
	ManualLockUntil int64  `json:"manual_lock_until"` // 0 = until unlocked
	NetGraceSec     int    `json:"net_grace_sec"`
	NetCountdownSec int    `json:"net_countdown_sec"`
	RequestOpen     bool   `json:"request_open"`
	// RequestBlocked: no request is possible right now (turned off, daily
	// limit reached or pause after a denial). The agent then hides the button.
	RequestBlocked bool `json:"request_blocked,omitempty"`
	// RequestBlockReason says why (the codes of the request API's errors:
	// "disabled", "limit:<n>", "pause:<min>"), so the status window can
	// explain it before the child tries.
	RequestBlockReason string `json:"request_block_reason,omitempty"`
	// The open request, if any.
	RequestMinutes int   `json:"request_minutes,omitempty"`
	RequestSentAt  int64 `json:"request_sent_at,omitempty"` // Unix seconds
	// TopApps is the person's usage today per app (all devices), most
	// first, at most TopAppsMax entries.
	TopApps []AppMinutes `json:"top_apps,omitempty"`
	// Windows are the person's time windows for the whole week; days
	// without windows are allowed all day. Empty: no windows at all.
	Windows []Window `json:"windows,omitempty"`
	// WindowExtUntil opens the windows until this time (Unix seconds,
	// 0 = none): a grant after or near the window end extends it.
	WindowExtUntil int64 `json:"window_ext_until,omitempty"`
}

// Window is a time window [From, To) on one weekday, in minutes after
// local midnight.
type Window struct {
	Weekday int `json:"weekday"` // 0 = Sunday, as time.Weekday
	From    int `json:"from"`    // 0..1439
	To      int `json:"to"`      // 1..1440
}

// TopAppsMax is the number of apps the server sends in AccountRules.TopApps.
const TopAppsMax = 5

// AppMinutes is the usage of one app. Key is the app key of MinuteReport
// ("desktop:<id>", "flatpak:<id>", "steam:<appid>", "rule:<key>",
// "scope:<name>").
type AppMinutes struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	Minutes int    `json:"minutes"`
}

// DesiredState is the desired state of a device.
type DesiredState struct {
	AgentVersion        string   `json:"agent_version"`
	AgentSHA256         string   `json:"agent_sha256"`
	ServerSSHPubKey     string   `json:"server_ssh_pub_key"`
	SSHUser             string   `json:"ssh_user"`
	NetworkLockUsers    []string `json:"network_lock_users"`
	NoAdminUsers        []string `json:"no_admin_users"`
	UpdatesAllowedUsers []string `json:"updates_allowed_users"`
	// ManagedUsers are all accounts assigned to a kid. They may not turn on
	// lingering for themselves (user services would outlive the session).
	// Older servers leave it out.
	ManagedUsers []string `json:"managed_users,omitempty"`
	AutoUpdates  bool     `json:"auto_updates"`
}

// AppRule maps child processes of a scope to their own app key.
type AppRule struct {
	Key          string `json:"key"`
	Name         string `json:"name"`
	ScopePrefix  string `json:"scope_prefix"`
	CmdlineRegex string `json:"cmdline_regex"`
}

// Command kinds.
const CommandUninstall = "uninstall"

// Command is an instruction from the server to the agent.
type Command struct {
	Kind string `json:"kind"`
}

// States of a time request.
const (
	RequestApproved = "approved"
	RequestDenied   = "denied"
)

// RequestUpdate tells the agent the decision on a request.
type RequestUpdate struct {
	UID     int    `json:"uid"`
	Status  string `json:"status"`
	Minutes int    `json:"minutes"`
}

// SyncResponse is the server's answer to a sync.
type SyncResponse struct {
	ServerTime     int64           `json:"server_time"`
	Rules          []AccountRules  `json:"rules"`
	Desired        DesiredState    `json:"desired"`
	AppRules       []AppRule       `json:"app_rules"`
	Commands       []Command       `json:"commands"`
	RequestUpdates []RequestUpdate `json:"request_updates"`
	// Messages are the open messages from the parents for the accounts on
	// this device. A message missing here is done (read, withdrawn or
	// expired) and goes off the screen. Older agents ignore the field.
	Messages []Message `json:"messages,omitempty"`
}

// Message is a message from the parents to the kid of an account.
type Message struct {
	ID          int64  `json:"id"`
	UID         int    `json:"uid"`
	Text        string `json:"text"`
	AckRequired bool   `json:"ack_required,omitempty"` // show a "Read" button and keep it until clicked
	Sound       bool   `json:"sound,omitempty"`        // play a sound the first time it shows
	SentBy      string `json:"sent_by,omitempty"`      // the parent's name
	SentAt      int64  `json:"sent_at"`                // Unix seconds
}

// TimeRequest is a request for more time.
type TimeRequest struct {
	UID     int    `json:"uid"`
	Minutes int    `json:"minutes"`
	Reason  string `json:"reason"`
}

// WaitResponse is the answer of GET /api/agent/wait?gen=N, the long poll
// over which the server pushes news to the agent. Gen is the server's
// current generation, to send with the next wait; Changed means something
// changed since N and the agent should sync now.
type WaitResponse struct {
	Gen     int64 `json:"gen"`
	Changed bool  `json:"changed"`
}

// EnrollRequest connects an agent to the server with a one-time code from
// the parent app (POST /api/agent/enroll). A PC that was connected to this
// server before sends its device token too and stays the same device.
type EnrollRequest struct {
	Code         string    `json:"code"`
	Hostname     string    `json:"hostname"`
	AgentVersion string    `json:"agent_version"`
	Packaged     bool      `json:"packaged,omitempty"` // as in SyncRequest
	Accounts     []Account `json:"accounts"`
}

// EnrollResponse carries the device's token. Kept: the server knew the PC
// already, so its state on the PC stays valid.
type EnrollResponse struct {
	Token string `json:"token"`
	Kept  bool   `json:"kept,omitempty"`
}
