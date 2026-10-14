package scts

type splunkVersion string

const (
	splunkVersionLatest         splunkVersion = "latest"
	splunkVersionBeta           splunkVersion = "beta"             // fails if beta release not avail
	splunkVersionBetaThenLatest splunkVersion = "beta-then-latest" // switch to latest if beta release not avail
)
