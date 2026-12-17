package catalog

// PromotionDecision is the pure result of comparing the persisted desired
// version with the best upstream version available for a tool.
type PromotionDecision struct {
	// Candidate is the newest version matching the tool channel.
	Candidate      string
	CandidateFound bool
	Promote        bool
	// BlockedReason explains why a candidate cannot be promoted.
	BlockedReason string
}

// DecidePromotion implements the latest/pinned rule:
//   - pinned tools never change automatically;
//   - latest tools only move when the candidate version is parseable, has the
//     required platform assets and sha256 values, and has a structurally valid
//     install description;
//   - a blocked candidate keeps the previous desired version.
func DecidePromotion(track, channel, desired string, versions []VersionView, install InstallDesc, platforms []Platform) PromotionDecision {
	decision := PromotionDecision{}
	if track == TrackPinned {
		return decision
	}
	names := make([]string, 0, len(versions))
	byName := make(map[string]VersionView, len(versions))
	for _, v := range versions {
		names = append(names, v.Version)
		byName[v.Version] = v
	}
	candidate, ok := LatestVersion(names, channel == ChannelPre)
	if !ok {
		return decision
	}
	decision.Candidate = candidate
	decision.CandidateFound = true
	if candidate == desired {
		return decision
	}
	ready, reason := VersionReady(install, byName[candidate], platforms)
	if !ready {
		decision.BlockedReason = reason
		return decision
	}
	decision.Promote = true
	return decision
}
