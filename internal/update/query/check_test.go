package query

import (
	"testing"

	"sidravia/internal/release"
	"sidravia/internal/update/internal/candidatecache"
	"sidravia/internal/update/internal/request"
)

func TestVersionHintKeepsEvidenceAndDisablesApplication(t *testing.T) {
	for _, reason := range []string{request.PortableDownloadOnly().Code, request.SystemPackageManaged} {
		t.Run(reason, func(t *testing.T) {
			offer := release.CheckResult{State: "available", PublisherVerified: true, Candidate: &release.Candidate{ID: "1:2", CanApply: true}}
			out := versionHint(candidatecache.State{Check: offer}, reason)
			got := out.Result.(candidatecache.State).Check
			if !out.OK || !got.PublisherVerified || got.State != "available" || got.Candidate == nil || got.Candidate.ID != "1:2" || got.Candidate.CanApply || got.Candidate.ApplyReason != reason {
				t.Fatalf("incorrect version hint: %+v", got)
			}
			empty := versionHint(candidatecache.State{Check: release.CheckResult{State: "no_compatible_release"}}, reason)
			if !empty.OK || empty.Result.(candidatecache.State).Check.Candidate != nil {
				t.Fatalf("unexpected release: %+v", empty)
			}
		})
	}
}
