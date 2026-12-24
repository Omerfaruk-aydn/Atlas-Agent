package server

import (
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/sage"
)

// Sage methods keep the minimal test coordinators in sync with the
// agent.Coordinator interface.

func (c *runCoordinator) SageStatus(string) proto.SageStatus { return proto.SageStatus{} }
func (c *runCoordinator) SagePersonas() []*sage.Persona      { return nil }
func (c *runCoordinator) InvalidateSage()                    {}
func (c *runCoordinator) SetSageOverride(string, *bool) bool { return false }
func (c *runCoordinator) SetSagePinned(string, []string)     {}

func (c *scriptedCoordinator) SageStatus(string) proto.SageStatus { return proto.SageStatus{} }
func (c *scriptedCoordinator) SagePersonas() []*sage.Persona      { return nil }
func (c *scriptedCoordinator) InvalidateSage()                    {}
func (c *scriptedCoordinator) SetSageOverride(string, *bool) bool { return false }
func (c *scriptedCoordinator) SetSagePinned(string, []string)     {}

func (s *stubCoordinator) SageStatus(string) proto.SageStatus { return proto.SageStatus{} }
func (s *stubCoordinator) SagePersonas() []*sage.Persona      { return nil }
func (s *stubCoordinator) InvalidateSage()                    {}
func (s *stubCoordinator) SetSageOverride(string, *bool) bool { return false }
func (s *stubCoordinator) SetSagePinned(string, []string)     {}
