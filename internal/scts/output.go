package scts

import "slices"

type outputFormat string

func (o outputFormat) IsValid() bool {
	return slices.Contains(outputFormats, o)
}

const (
	outputFormatText outputFormat = "text"
	outputFormatJSON outputFormat = "json"
)

var outputFormats = []outputFormat{
	outputFormatText,
	outputFormatJSON,
}
