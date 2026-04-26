package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Client struct {
	backendURL string
	apiKey     string
	httpClient *http.Client
}

type ScanResponse struct {
	MachineID string        `json:"machine_id"`
	Results   []CompatScore `json:"results"`
}

type CompatScore struct {
	VendorID          string  `json:"vendor_id"`
	DeviceID          string  `json:"device_id"`
	RiskLevel         string  `json:"risk_level"`
	AvgScore          float64 `json:"avg_score"`
	RecommendedDriver string  `json:"recommended_driver"`
}

type OutcomePayload struct {
	MachineID     string `json:"machine_id"`
	VendorID      string `json:"vendor_id"`
	DeviceID      string `json:"device_id"`
	DriverVersion string `json:"driver_version"`
	OSVersion     string `json:"os_version"`
	Result        string `json:"result"`
	ErrorCode     string `json:"error_code"`
}

type DriverInfo struct {
	VendorID          string  `json:"vendor_id"`
	DeviceID          string  `json:"device_id"`
	RecommendedDriver string  `json:"recommended_driver"`
	DownloadURL       string  `json:"download_url"`
	RiskLevel         string  `json:"risk_level"`
	AvgScore          float64 `json:"avg_score"`
}

func NewClient(backendURL, apiKey string) *Client {
	return &Client{
		backendURL: strings.TrimRight(backendURL, "/"),
		apiKey:     apiKey,
		httpClient: &http.Client{Timeout: 10 * time.Second},
	}
}

func (c *Client) PostScan(ctx context.Context, scan ScanResult) (ScanResponse, error) {
	var responsePayload ScanResponse
	request, err := c.newJSONRequest(ctx, http.MethodPost, "/api/v1/agent/scan", scan)
	if err != nil {
		return responsePayload, err
	}

	response, err := c.httpClient.Do(request)
	if err != nil {
		return responsePayload, fmt.Errorf("post scan: %w", err)
	}
	defer closeBody(response.Body)

	if response.StatusCode != http.StatusOK {
		body, readErr := io.ReadAll(response.Body)
		if readErr != nil {
			return responsePayload, fmt.Errorf("post scan status %d; read body: %w", response.StatusCode, readErr)
		}
		return responsePayload, fmt.Errorf("post scan status %d: %s", response.StatusCode, strings.TrimSpace(string(body)))
	}

	if err := json.NewDecoder(response.Body).Decode(&responsePayload); err != nil {
		return responsePayload, fmt.Errorf("decode scan response: %w", err)
	}
	return responsePayload, nil
}

func (c *Client) PostOutcome(ctx context.Context, outcome OutcomePayload) error {
	request, err := c.newJSONRequest(ctx, http.MethodPost, "/api/v1/agent/outcome", outcome)
	if err != nil {
		return err
	}

	response, err := c.httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("post outcome: %w", err)
	}
	defer closeBody(response.Body)

	if response.StatusCode != http.StatusNoContent {
		return fmt.Errorf("post outcome status %d", response.StatusCode)
	}
	return nil
}

func (c *Client) GetDriverInfo(ctx context.Context, vendorID, deviceID string) (DriverInfo, error) {
	var info DriverInfo
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.backendURL+"/api/v1/agent/drivers/"+vendorID+"/"+deviceID, nil)
	if err != nil {
		return info, fmt.Errorf("create driver request: %w", err)
	}
	c.authorize(request)

	response, err := c.httpClient.Do(request)
	if err != nil {
		return info, fmt.Errorf("get driver info: %w", err)
	}
	defer closeBody(response.Body)

	if response.StatusCode == http.StatusNotFound {
		return info, fmt.Errorf("driver not found")
	}
	if response.StatusCode != http.StatusOK {
		return info, fmt.Errorf("get driver info status %d", response.StatusCode)
	}

	if err := json.NewDecoder(response.Body).Decode(&info); err != nil {
		return info, fmt.Errorf("decode driver info: %w", err)
	}
	return info, nil
}

func (c *Client) newJSONRequest(ctx context.Context, method string, path string, body interface{}) (*http.Request, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	request, err := http.NewRequestWithContext(ctx, method, c.backendURL+path, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	c.authorize(request)
	request.Header.Set("Content-Type", "application/json")
	return request, nil
}

func (c *Client) authorize(request *http.Request) {
	request.Header.Set("Authorization", "Bearer "+c.apiKey)
}

func closeBody(body io.Closer) {
	if err := body.Close(); err != nil {
		fmt.Printf("[DeviceSync] warning: close response body: %v\n", err)
	}
}
