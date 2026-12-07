package protocol

// JobCounts always describes all retained broker jobs, independent of filters.
// Attention comprises failed, cancelled, timed_out, expired and outcome_unknown.
type JobCounts struct {
	Total     int `json:"total"`
	Active    int `json:"active"`
	Succeeded int `json:"succeeded"`
	Attention int `json:"attention"`
	// Cancelling counts jobs where a cancellation has been requested and the
	// job has not settled: the request is recorded, the endpoint has not
	// reported termination. It is deliberately separate from Attention, which
	// covers outcomes that are already settled but unresolved.
	Cancelling int `json:"cancelling"`
}

type JobList struct {
	Jobs   []JobSummary `json:"jobs"`
	Total  int          `json:"total"`
	Offset int          `json:"offset"`
	Limit  int          `json:"limit"`
	Counts JobCounts    `json:"counts"`
}

// TransferCounts always describes all retained broker transfers, independent of
// filters. Attention comprises failed, aborted and expired: transfers that
// stopped short of completion. Active is work still staged for chunks.
type TransferCounts struct {
	Total     int `json:"total"`
	Active    int `json:"active"`
	Succeeded int `json:"succeeded"`
	Attention int `json:"attention"`
}

type TransferList struct {
	Transfers []Transfer     `json:"transfers"`
	Total     int            `json:"total"`
	Offset    int            `json:"offset"`
	Limit     int            `json:"limit"`
	Counts    TransferCounts `json:"counts"`
}
