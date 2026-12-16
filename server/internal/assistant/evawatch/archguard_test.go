package evawatch_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/archguard/domainrules"
)

// The domain rules for the eva watch package and the assistant code that
// imports it (docs/server/architecture.md "Domain model").
func TestDomainRules(t *testing.T) { domainrules.Check(t) }
