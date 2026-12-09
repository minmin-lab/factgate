package main

import "time"

const recordSchema = "taskgate-final-v5-grain-record-v1"

type facts struct {
	Release    int64 `json:"release"`
	Dependency int64 `json:"dependency"`
	Outcome    int64 `json:"outcome"`
}

type latency struct {
	Warmups      int       `json:"warmups"`
	Samples      int       `json:"samples"`
	MS           []float64 `json:"ms"`
	P50MS        float64   `json:"p50_ms"`
	P95MS        float64   `json:"p95_ms"`
	MeanMS       float64   `json:"mean_ms"`
	ChargedTotal facts     `json:"charged_total"`
	Truncated    string    `json:"truncated,omitempty"`
}

type queryRecord struct {
	Name               string             `json:"name"`
	SQL                string             `json:"sql"`
	Months             []string           `json:"months"`
	EvidenceFields     []string           `json:"evidence_fields"`
	ResultRows         int64              `json:"result_rows"`
	FirstMS            float64            `json:"first_ms"`
	PipelineMS         map[string]float64 `json:"pipeline_ms,omitempty"`
	Charged            facts              `json:"charged"`
	Actual             facts              `json:"actual"`
	ExpectedDependency int64              `json:"expected_dependency"`
	ExpectedFormula    string             `json:"expected_dependency_formula"`
	DependencyMatches  bool               `json:"dependency_matches_independent_count"`
	Replay             *latency           `json:"replay,omitempty"`
	Error              string             `json:"error,omitempty"`
}

type phaseRecord struct {
	Seconds         float64 `json:"seconds"`
	PeakRSSBytes    int64   `json:"peak_rss_bytes,omitempty"`
	CgroupPeakBytes int64   `json:"cgroup_memory_peak_bytes,omitempty"`
	CgroupMemoryMax int64   `json:"cgroup_memory_max_bytes,omitempty"`
	OOMKills        int64   `json:"oom_kills,omitempty"`
	ExitError       string  `json:"exit_error,omitempty"`
}

type record struct {
	Schema        string                  `json:"schema"`
	Experiment    string                  `json:"experiment"`
	Class         string                  `json:"experiment_class"`
	ArmID         string                  `json:"arm_id"`
	Months        int                     `json:"months"`
	Grain         string                  `json:"grain"`
	Width         string                  `json:"width"`
	Columns       int                     `json:"columns"`
	GitCommit     string                  `json:"git_commit"`
	StartedAt     time.Time               `json:"started_at"`
	ArmTimeout    string                  `json:"arm_timeout"`
	CapsLifted    bool                    `json:"size_caps_lifted"`
	CapLiftNote   string                  `json:"size_caps_note,omitempty"`
	Host          map[string]string       `json:"host"`
	Dataset       map[string]string       `json:"dataset"`
	SourceRows    int64                   `json:"source_rows"`
	SourceBlocks  int64                   `json:"source_blocks"`
	PublishedRows int64                   `json:"published_rows"`
	Phases        map[string]*phaseRecord `json:"phases"`
	Bundle        struct {
		Bytes          int64            `json:"bytes"`
		Files          map[string]int64 `json:"files"`
		HotBytes       int64            `json:"hot_bytes"`
		ManifestDigest string           `json:"manifest_digest,omitempty"`
	} `json:"bundle"`
	Gateway struct {
		StartupSeconds          float64        `json:"startup_seconds"`
		RSSAfterLoadBytes       int64          `json:"rss_after_load_bytes"`
		PeakRSSAfterLoadBytes   int64          `json:"peak_rss_after_load_bytes"`
		CgroupPeakAfterLoad     int64          `json:"cgroup_memory_peak_after_load_bytes"`
		DictionaryHotBytes      int64          `json:"dictionary_hot_bytes"`
		ConfiguredHotLimitBytes int64          `json:"configured_hot_limit_bytes"`
		RSSAfterWorkloadBytes   int64          `json:"rss_after_workload_bytes"`
		PeakRSSAfterWorkload    int64          `json:"peak_rss_after_workload_bytes"`
		CgroupPeakAfterWorkload int64          `json:"cgroup_memory_peak_after_workload_bytes"`
		Diagnostic              map[string]any `json:"activation_diagnostic,omitempty"`
	} `json:"gateway"`
	Task    map[string]any `json:"task,omitempty"`
	Queries []*queryRecord `json:"queries"`
	Totals  facts          `json:"charged_totals"`
	// PendingArtifactRetries counts same-request_id retries after CONFLICT
	// (Parquet promotion still pending); their wait is inside the latency.
	PendingArtifactRetries int `json:"pending_artifact_retries"`
	Outcome                struct {
		Status         string  `json:"status"`
		Phase          string  `json:"phase,omitempty"`
		Error          string  `json:"error,omitempty"`
		ElapsedSeconds float64 `json:"elapsed_seconds"`
		PeakMemory     int64   `json:"peak_memory_bytes_at_failure,omitempty"`
	} `json:"outcome"`
}
