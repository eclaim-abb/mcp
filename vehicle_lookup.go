package main

import (
	"context"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type licenseLookupInput struct {
	LicenseNumber string `json:"license_number" jsonschema:"Nomor polisi kendaraan"`
}

type chasisLookupInput struct {
	ChasisNumber string `json:"chasis_number" jsonschema:"Nomor rangka kendaraan"`
}

type engineLookupInput struct {
	EngineNumber string `json:"engine_number" jsonschema:"Nomor mesin kendaraan"`
}

type claimMatch struct {
	RegistrationNumber string `json:"claim_reg_id"`
	LossDate           string `json:"claim_loss_date"`
}

type claimMatches struct {
	Claims []claimMatch `json:"claim_reg_ids"`
}

func (c *claimChecker) addVehicleLookupTools(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_claim_status_by_license",
		Description: "Find claim registration IDs and loss dates by license plate. Use get_claim_status with a selected ID to verify the registered phone digits and retrieve status.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input licenseLookupInput) (*mcp.CallToolResult, claimMatches, error) {
		return c.lookupVehicle(ctx, "license", input.LicenseNumber)
	})
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_claim_status_by_chasis",
		Description: "Find claim registration IDs and loss dates by chassis number. Use get_claim_status with a selected ID to verify the registered phone digits and retrieve status.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input chasisLookupInput) (*mcp.CallToolResult, claimMatches, error) {
		return c.lookupVehicle(ctx, "chasis", input.ChasisNumber)
	})
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_claim_status_by_engine",
		Description: "Find claim registration IDs and loss dates by engine number. Use get_claim_status with a selected ID to verify the registered phone digits and retrieve status.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input engineLookupInput) (*mcp.CallToolResult, claimMatches, error) {
		return c.lookupVehicle(ctx, "engine", input.EngineNumber)
	})
}

func (c *claimChecker) lookupVehicle(ctx context.Context, trackingType, value string) (*mcp.CallToolResult, claimMatches, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, claimMatches{}, errInvalidInput
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	var response struct {
		Data claimMatches `json:"data"`
	}
	err := c.postForm(ctx, trackingPath, c.trackingForm(trackingType, value), &response)
	if err == errClaimNotFound {
		return nil, claimMatches{Claims: []claimMatch{}}, nil
	}
	if err != nil {
		return nil, claimMatches{}, err
	}
	if response.Data.Claims == nil {
		return nil, claimMatches{}, errUnavailable
	}
	return nil, response.Data, nil
}

func (c *claimChecker) trackingForm(trackingType, value string) url.Values {
	return url.Values{
		"params_data_client":   {c.clientID},
		"params_data_tracking": {value},
		"params_tracking_type": {trackingType},
	}
}
