package agentupgrade

import (
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Productie 19/12: een nieuwe agent gaat eerst naar één node, liefst
// buiten prod; de rest volgt als die terug is met de nieuwe agent.
func TestAutoTodoCanary(t *testing.T) {
	prodC, testC := uuid.New(), uuid.New()
	ag := func(name string, c uuid.UUID, env store.Environment, state string) Agent {
		return Agent{NodeID: uuid.New(), Hostname: name, ClusterID: &c, ClusterEnv: string(env), Online: true, State: state, Auto: state == StateOutdated}
	}
	names := func(as []Agent) (out []string) {
		for _, a := range as {
			out = append(out, a.Hostname)
		}
		return out
	}
	ov := Overview{Running: map[uuid.UUID]uuid.UUID{}, Agents: []Agent{
		ag("prod1", prodC, store.EnvironmentProd, StateOutdated),
		ag("prod2", prodC, store.EnvironmentProd, StateOutdated),
		ag("test1", testC, store.EnvironmentTest, StateOutdated),
		ag("test2", testC, store.EnvironmentTest, StateOutdated),
	}}
	if got := names(autoTodo(ov, false)); len(got) != 1 || got[0] != "test1" {
		t.Fatalf("eerste node: %v", got)
	}
	// Terwijl de eerste node loopt: niets anders.
	ov.Running[testC] = uuid.New()
	if got := autoTodo(ov, false); len(got) != 0 {
		t.Fatalf("tijdens de eerste node: %v", names(got))
	}
	// test1 is terug met de nieuwe agent: de rest mag.
	delete(ov.Running, testC)
	ov.Agents[2].State, ov.Agents[2].Auto = StateCurrent, false
	if got := names(autoTodo(ov, false)); len(got) != 3 {
		t.Fatalf("na de eerste node: %v", got)
	}
	// Alleen prod: één prodnode eerst.
	ov.Agents = ov.Agents[:2]
	if got := names(autoTodo(ov, false)); len(got) != 1 || got[0] != "prod1" {
		t.Fatalf("alleen prod: %v", got)
	}
	// Een node die uit staat telt niet als bewezen.
	ov.Agents = append(ov.Agents, ag("test9", testC, store.EnvironmentTest, StateCurrent))
	ov.Agents[2].Online = false
	if got := autoTodo(ov, false); len(got) != 1 {
		t.Fatalf("offline bewijs: %v", names(got))
	}
}
