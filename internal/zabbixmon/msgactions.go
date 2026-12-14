package zabbixmon

import (
	"context"
	"slices"
)

// MessageAction is een actieve Zabbix-actie (triggers) die zelf berichten
// stuurt. De centrale meldingen (8/12) tonen ze: naast ClusterForge geven ze
// dubbele meldingen, behalve de actie die meldt dat ClusterForge zelf plat
// ligt (dat kan ClusterForge niet zelf).
type MessageAction struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// MessageActions geeft de ingeschakelde trigger-acties met een
// operatie "bericht sturen".
func (s *Service) MessageActions(ctx context.Context) ([]MessageAction, error) {
	api, _, err := s.Client(ctx)
	if err != nil {
		return nil, err
	}
	var raw []struct {
		ActionID   string `json:"actionid"`
		Name       string `json:"name"`
		Operations []struct {
			Type zint `json:"operationtype"`
		} `json:"operations"`
		Recovery []struct {
			Type zint `json:"operationtype"`
		} `json:"recovery_operations"`
	}
	if err := api.Call(ctx, "action.get", map[string]any{
		"output":                   []string{"actionid", "name"},
		"filter":                   map[string]any{"eventsource": 0, "status": 0},
		"selectOperations":         []string{"operationtype"},
		"selectRecoveryOperations": []string{"operationtype"},
	}, &raw); err != nil {
		return nil, err
	}
	out := []MessageAction{}
	for _, a := range raw {
		msg := slices.ContainsFunc(a.Operations, func(o struct {
			Type zint `json:"operationtype"`
		}) bool {
			return o.Type == 0
		}) || slices.ContainsFunc(a.Recovery, func(o struct {
			Type zint `json:"operationtype"`
		}) bool {
			return o.Type == 0 || o.Type == 11
		})
		if msg {
			out = append(out, MessageAction{ID: a.ActionID, Name: a.Name})
		}
	}
	return out, nil
}
