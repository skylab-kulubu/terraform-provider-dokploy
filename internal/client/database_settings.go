package client

import (
	"encoding/json"
)

// DatabaseSettings are the network, argument and Docker Swarm settings that Dokploy stores the same way for every
// database type. Nil values are not sent, so Dokploy keeps its own.
type DatabaseSettings struct {
	Args                 []string `json:"args"`
	NetworkIds           []string `json:"networkIds"`
	DetachDokployNetwork *bool    `json:"detachDokployNetwork"`
	StopGracePeriodSwarm *int64   `json:"stopGracePeriodSwarm"` // nanoseconds

	HealthCheckSwarm    json.RawMessage `json:"healthCheckSwarm"`
	RestartPolicySwarm  json.RawMessage `json:"restartPolicySwarm"`
	PlacementSwarm      json.RawMessage `json:"placementSwarm"`
	UpdateConfigSwarm   json.RawMessage `json:"updateConfigSwarm"`
	RollbackConfigSwarm json.RawMessage `json:"rollbackConfigSwarm"`
	ModeSwarm           json.RawMessage `json:"modeSwarm"`
	LabelsSwarm         json.RawMessage `json:"labelsSwarm"`
	NetworkSwarm        json.RawMessage `json:"networkSwarm"`
	EndpointSpecSwarm   json.RawMessage `json:"endpointSpecSwarm"`
	UlimitsSwarm        json.RawMessage `json:"ulimitsSwarm"`
}

// addTo puts the settings that are not nil into an update payload.
func (s DatabaseSettings) addTo(payload map[string]interface{}) {
	if s.Args != nil {
		payload["args"] = s.Args
	}
	if s.NetworkIds != nil {
		payload["networkIds"] = s.NetworkIds
	}
	if s.DetachDokployNetwork != nil {
		payload["detachDokployNetwork"] = *s.DetachDokployNetwork
	}
	if s.StopGracePeriodSwarm != nil {
		payload["stopGracePeriodSwarm"] = *s.StopGracePeriodSwarm
	}
	for key, value := range map[string]json.RawMessage{
		"healthCheckSwarm": s.HealthCheckSwarm, "restartPolicySwarm": s.RestartPolicySwarm, "placementSwarm": s.PlacementSwarm,
		"updateConfigSwarm": s.UpdateConfigSwarm, "rollbackConfigSwarm": s.RollbackConfigSwarm, "modeSwarm": s.ModeSwarm,
		"labelsSwarm": s.LabelsSwarm, "networkSwarm": s.NetworkSwarm, "endpointSpecSwarm": s.EndpointSpecSwarm,
		"ulimitsSwarm": s.UlimitsSwarm,
	} {
		if value != nil {
			payload[key] = value
		}
	}
}
