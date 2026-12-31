package main

import "slices"

func scenarios() []Scenario {
	return slices.Concat(loginScenarios(), fuzzScenarios(), commandScenarios(), npcScenarios(), worldScenarios(),
		questScenarios(), useScenarios(), skillScenarios(), flowScenarios())
}
