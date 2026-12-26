// Package apps holds the static application credentials for one gateway.
package apps

import "errors"

type Application struct {
	ID, Key, Secret               string
	PingInterval, ActivityTimeout int
	AllowedOrigins                []string
	MaxMessageSize                int
	MaxConnections                *int
	RateLimiting                  *RateLimiting
}

type RateLimiting struct {
	Enabled                   bool
	MaxAttempts, DecaySeconds int
	TerminateOnLimit          bool
}

func (a *Application) HasMaxConnectionLimit() bool { return a.MaxConnections != nil }

var ErrUnknownApp = errors.New("invalid application")

type Store interface {
	FindByID(string) (*Application, error)
	FindByKey(string) (*Application, error)
}

type Manager []*Application

func NewManager(apps []*Application) Manager { return apps }

func (m Manager) FindByID(id string) (*Application, error) {
	for _, a := range m {
		if a.ID == id {
			return a, nil
		}
	}
	return nil, ErrUnknownApp
}

func (m Manager) FindByKey(key string) (*Application, error) {
	for _, a := range m {
		if a.Key == key {
			return a, nil
		}
	}
	return nil, ErrUnknownApp
}
