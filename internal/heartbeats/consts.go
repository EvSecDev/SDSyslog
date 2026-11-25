package heartbeats

const (
	CtxKeyID              string = "__d3-heartbeat"
	CtxKeyIntervalSeconds string = "intervalSeconds"
	CtxKeyPacketCount     string = "packetCount"

	stateFileName string = "recv-hosts.state"
)
