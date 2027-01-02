package proxy

import "github.com/arixbit/xiaomu-mobile/internal/hlsad"

type AdCut = hlsad.AdCut
type AdPlan = hlsad.AdPlan

func singleVariant(body, base string) string {
	return hlsad.SingleVariant(body, base)
}

func filterVOD(body, base string) (string, AdPlan) {
	out, plan := hlsad.Filter(body, base)
	if len(plan.Cuts) == 0 {
		// The proxy publishes a timeline only for a filtered playlist.
		return body, AdPlan{}
	}
	return out, plan
}
