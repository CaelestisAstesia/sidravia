package application

import (
	"context"
	"encoding/json"

	"sidravia/internal/connection/auth"
	"sidravia/internal/connection/auth/protocol"
	profilevalue "sidravia/internal/connection/profile"
	profilecatalog "sidravia/internal/connection/profile/catalog"
	"sidravia/internal/ipc/contract"
)

type profileApplication interface {
	ListInstitutionProfiles(context.Context) ([]profilevalue.Summary, error)
}

var _ profileApplication = (*Application)(nil)

func dispatchProfile(application profileApplication, ctx context.Context, method string, payload json.RawMessage) (json.RawMessage, *contract.Error) {
	if method != contract.MethodProfileList {
		return nil, &contract.Error{
			Code:    contract.ErrorCodeUnknownMethod,
			Message: "unsupported profile method",
		}
	}
	if err := contract.DecodeEmptyPayload(payload); err != nil {
		return nil, &contract.Error{
			Code:    contract.ErrorCodeInvalidArgument,
			Message: "malformed profile payload",
		}
	}
	summaries, err := application.ListInstitutionProfiles(ctx)
	if err != nil {
		return nil, &contract.Error{
			Code:    contract.ErrorCodeProfileOperationFailed,
			Message: "profile operation failed",
		}
	}
	results := make([]contract.ProfileSummaryResult, 0, len(summaries))
	for _, summary := range summaries {
		var announcement *contract.ProfileAnnouncementResult
		if summary.Announcement != nil {
			announcement = &contract.ProfileAnnouncementResult{URL: summary.Announcement.URL, ClientWidth: summary.Announcement.ClientWidth, ClientHeight: summary.Announcement.ClientHeight}
		}
		results = append(results, contract.ProfileSummaryResult{
			OverrideSchemaVersion:    summary.OverrideSchemaVersion,
			InstitutionProfileID:     string(summary.InstitutionProfileID),
			Announcement:             announcement,
			DisplayName:              summary.DisplayName,
			AuthenticationProtocolID: string(summary.AuthenticationProtocolID),
		})
	}
	result, err := contract.MarshalProfileListResult(contract.ProfileListResult{Profiles: results})
	if err != nil {
		return nil, &contract.Error{
			Code:    contract.ErrorCodeProfileOperationFailed,
			Message: "failed to encode profile list",
		}
	}
	return result, nil
}

type profileReader struct {
	catalog   *profilecatalog.ProfileCatalog
	protocols *protocol.AuthenticationProtocolRegistry
}

// OpenServiceProfiles loads only the shipped institutions. No authentication
// resolver, user configuration or session supervisor is needed.
func OpenServiceProfiles(ctx context.Context, dir string, protocols *protocol.AuthenticationProtocolRegistry) (profileApplication, error) {
	catalog, err := profilecatalog.LoadProfileCatalogFromDirectory(ctx, dir, auth.ValidateInstitution)
	if err != nil {
		return nil, err
	}
	return profileReader{catalog, protocols}, nil
}

func (reader profileReader) ListInstitutionProfiles(ctx context.Context) ([]profilevalue.Summary, error) {
	summaries, err := reader.catalog.ListSummaries(ctx)
	if err != nil {
		return nil, err
	}
	for i := range summaries {
		factory, err := reader.protocols.GetFactory(summaries[i].AuthenticationProtocolID)
		if err == nil {
			summaries[i].OverrideSchemaVersion = overrideSchemaVersion(factory)
		}
	}
	return summaries, nil
}
