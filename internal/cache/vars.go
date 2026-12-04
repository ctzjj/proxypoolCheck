package cache

var (
	AllProxiesCount    = 0
	SSRProxiesCount    = 0
	SSProxiesCount     = 0
	VmessProxiesCount  = 0
	TrojanProxiesCount = 0

	UsableProxiesCount = 0

	// TypeCounts breaks the pool down by protocol for the dashboard. It is a
	// slice, not fixed fields, so protocols the core gains later show up
	// without touching the template again.
	TypeCounts []TypeCount

	LastCrawlTime = "Loading……"
)

type TypeCount struct {
	Type  string
	Count int
}
