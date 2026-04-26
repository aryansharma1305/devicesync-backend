package models

type DeviceInput struct {
	VendorID      string `json:"vendor_id"`
	DeviceID      string `json:"device_id"`
	Class         string `json:"class"`
	Name          string `json:"name"`
	CurrentDriver string `json:"current_driver"`
}

type CompatResult struct {
	VendorID          string  `json:"vendor_id"`
	DeviceID          string  `json:"device_id"`
	RiskLevel         string  `json:"risk_level"`
	AvgScore          float64 `json:"avg_score"`
	RecommendedDriver string  `json:"recommended_driver"`
}
