package main

import "github.com/asari194617/audacity-tools/devtools/internal/testworkflow"

func (s suite) projectRequest(request object, expectedStatus int) object {
	return s.cliJSON([]string{"projects", "-"}, testworkflow.CLIOptions{
		Input: jsonText(request), Status: expectedStatus,
	})
}

func pcmPeak(samples []int16) int {
	var peak int
	for _, sample := range samples {
		magnitude := int(sample)
		if magnitude < 0 {
			magnitude = -magnitude
		}
		peak = max(peak, magnitude)
	}
	return peak
}
