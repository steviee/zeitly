// Package protocol enthält die JSON-Typen, die Agent und Server austauschen.
package protocol

// Account ist ein Linux-Benutzerkonto auf einem Rechner.
type Account struct {
	UID      int    `json:"uid"`
	Username string `json:"username"`
	Shell    string `json:"shell"`
}

// MinuteReport meldet eine genutzte Minute eines Kontos.
type MinuteReport struct {
	UID    int               `json:"uid"`
	Minute int64             `json:"minute"` // Unix-Sekunden, auf Minute abgerundet
	Apps   map[string]string `json:"apps"`   // App-Schlüssel → Anzeigename
}

// Event-Arten.
const (
	EventNetDown        = "net_down"
	EventNetUp          = "net_up"
	EventLocked         = "locked"
	EventTerminated     = "terminated"
	EventRepaired       = "repaired"
	EventReconcileError = "reconcile_error"
	EventClockSkew      = "clock_skew"
	EventAgentError     = "agent_error"
)

// Event ist ein Ereignis auf einem Rechner.
type Event struct {
	ID   string            `json:"id"`
	Kind string            `json:"kind"`
	At   int64             `json:"at"`
	Data map[string]string `json:"data,omitempty"`
}

// Zustände eines Sollzustand-Teils.
const (
	PartOK       = "ok"
	PartRepaired = "repaired"
	PartRemoved  = "removed"
	PartError    = "error"
)

// PartStatus ist der Zustand eines Teils des Sollzustands.
type PartStatus struct {
	Part   string `json:"part"`
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
}

// SyncRequest schickt der Agent bei jedem Abgleich.
type SyncRequest struct {
	AgentVersion string         `json:"agent_version"`
	Hostname     string         `json:"hostname"`
	Accounts     []Account      `json:"accounts"`
	Minutes      []MinuteReport `json:"minutes"`
	Events       []Event        `json:"events"`
	Parts        []PartStatus   `json:"parts"`
	ClockUnix    int64          `json:"clock_unix"`
}

// AccountRules sind die Regeln für ein Konto, Stand Server.
type AccountRules struct {
	UID             int    `json:"uid"`
	Managed         bool   `json:"managed"`
	PersonID        int64  `json:"person_id"`
	DailyBudgetMin  *int   `json:"daily_budget_min"` // nil = kein Limit
	GrantedMin      int    `json:"granted_min"`
	UsedMin         int    `json:"used_min"` // Personenverbrauch heute, alle Rechner
	ResetHHMM       string `json:"reset_hhmm"`
	ManualLock      bool   `json:"manual_lock"`
	ManualLockUntil int64  `json:"manual_lock_until"` // 0 = bis Freigabe
	NetGraceSec     int    `json:"net_grace_sec"`
	NetCountdownSec int    `json:"net_countdown_sec"`
	RequestOpen     bool   `json:"request_open"`
	// RequestBlocked: gerade keine Anfrage möglich (abgeschaltet, Tageslimit
	// erreicht oder Pause nach Ablehnung). Der Agent zeigt dann keinen Knopf.
	RequestBlocked bool `json:"request_blocked,omitempty"`
}

// DesiredState ist der Sollzustand eines Rechners.
type DesiredState struct {
	AgentVersion        string   `json:"agent_version"`
	AgentSHA256         string   `json:"agent_sha256"`
	ServerSSHPubKey     string   `json:"server_ssh_pub_key"`
	SSHUser             string   `json:"ssh_user"`
	NetworkLockUsers    []string `json:"network_lock_users"`
	NoAdminUsers        []string `json:"no_admin_users"`
	UpdatesAllowedUsers []string `json:"updates_allowed_users"`
	AutoUpdates         bool     `json:"auto_updates"`
}

// AppRule ordnet Kindprozesse eines Scopes einem eigenen App-Schlüssel zu.
type AppRule struct {
	Key          string `json:"key"`
	Name         string `json:"name"`
	ScopePrefix  string `json:"scope_prefix"`
	CmdlineRegex string `json:"cmdline_regex"`
}

// Befehls-Arten.
const CommandUninstall = "uninstall"

// Command ist ein Befehl des Servers an den Agenten.
type Command struct {
	Kind string `json:"kind"`
}

// Status einer Zeitanfrage.
const (
	RequestApproved = "approved"
	RequestDenied   = "denied"
)

// RequestUpdate teilt dem Agenten eine Entscheidung zu einer Anfrage mit.
type RequestUpdate struct {
	UID     int    `json:"uid"`
	Status  string `json:"status"`
	Minutes int    `json:"minutes"`
}

// SyncResponse ist die Antwort des Servers auf einen Abgleich.
type SyncResponse struct {
	ServerTime     int64           `json:"server_time"`
	Rules          []AccountRules  `json:"rules"`
	Desired        DesiredState    `json:"desired"`
	AppRules       []AppRule       `json:"app_rules"`
	Commands       []Command       `json:"commands"`
	RequestUpdates []RequestUpdate `json:"request_updates"`
}

// TimeRequest ist eine Anfrage nach mehr Zeit.
type TimeRequest struct {
	UID     int    `json:"uid"`
	Minutes int    `json:"minutes"`
	Reason  string `json:"reason"`
}
