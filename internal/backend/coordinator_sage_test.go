package backend

import (
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/sage"
)

// Sage methods keep the minimal test coordinators in sync with the
// agent.Coordinator interface.

func (c *blockingCoordinator) SageStatus(string) proto.SageStatus { return proto.SageStatus{} }
func (c *blockingCoordinator) SagePersonas() []*sage.Persona      { return nil }
func (c *blockingCoordinator) InvalidateSage()                    {}
func (c *blockingCoordinator) SetSageOverride(string, *bool) bool { return false }
func (c *blockingCoordinator) SetSagePinned(string, []string)     {}

func (c *errorCoordinator) SageStatus(string) proto.SageStatus { return proto.SageStatus{} }
func (c *errorCoordinator) SagePersonas() []*sage.Persona      { return nil }
func (c *errorCoordinator) InvalidateSage()                    {}
func (c *errorCoordinator) SetSageOverride(string, *bool) bool { return false }
func (c *errorCoordinator) SetSagePinned(string, []string)     {}
