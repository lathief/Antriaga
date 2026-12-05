package logger

// Stable structured log event names (blueprint §16.3).
const (
	EventHTTPRequestCompleted = "http.request_completed"
	EventComponentStarted     = "component.started"
	EventComponentStopping    = "component.stopping"
	EventComponentStopped     = "component.stopped"
)
