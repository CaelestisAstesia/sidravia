package daemonconn

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"sidravia/internal/connection/binding"
	"sidravia/internal/ipc/contract"
)

type configurationQueryClient struct {
	Client
	call func(context.Context, string, json.RawMessage) (contract.Response, error)
}

func (client configurationQueryClient) Call(ctx context.Context, method string, payload json.RawMessage) (contract.Response, error) {
	return client.call(ctx, method, payload)
}

func TestReadConfigurationsStopsPagingWhenCallerCancels(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	page, err := contract.MarshalConfigurationListResult(contract.ConfigurationListResult{
		StorageProtection: "protected",
		Configurations: []contract.ConfigurationResult{{
			ConfigurationID: "first", InstitutionProfileID: "school", Username: "test",
			InstitutionDisplayName: "School", AuthenticationProtocolID: "drcom520d",
			RuntimeAvailability: "available", StorageProtection: "protected",
			NetworkBindingPolicy: contract.NetworkBindingPolicyFromDomain(binding.Policy{Mode: binding.AutomaticallySelectLatestAvailable}),
		}},
		NextCursor: "next",
	})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	client := configurationQueryClient{call: func(got context.Context, method string, payload json.RawMessage) (contract.Response, error) {
		calls++
		if got != ctx || method != contract.MethodConfigurationList || string(payload) != "{}" {
			t.Fatalf("unexpected page request %s %s", method, payload)
		}
		cancel()
		return contract.NewSuccessResponse("first-page", page), nil
	}}
	if _, err := ReadConfigurations(ctx, client); !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("canceled list made %d calls, err = %v", calls, err)
	}
}
