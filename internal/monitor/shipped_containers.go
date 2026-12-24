package monitor

// TemplateContainers follows the Docker containers of a node one by one.
// The template "ClusterForge Linux-node" counts what is wrong on the node
// and raises the alarm; this one gives every container its own values,
// with their history. It is linked to nothing by itself: one node can run
// dozens of containers, so it is for the nodes, the cluster or the kind of
// node whose containers are worth following. Its rules only show
// (informational), so no alert goes out twice.
const TemplateContainers = "ClusterForge Docker-containers"

// Names of the rules per container.
const (
	containerSick  = "Container {#CONTAINER}: niet gezond"
	containerLoop  = "Container {#CONTAINER}: blijft herstarten"
	containerOOM   = "Container {#CONTAINER}: proces gestopt wegens geheugentekort (OOM)"
	containerStale = "Container {#CONTAINER}: image ouder dan de termijn"
)

func containersTemplate() shippedTemplate {
	key := func(what string) string { return "cf.docker.container[{#CONTAINER}," + what + "]" }
	k := func(what string) string { return "/" + TemplateContainers + "/" + key(what) }
	item := func(what, name, valueType, units, delay string) ItemInput {
		return ItemInput{Key: key(what), Name: name, Type: "agent", ValueType: valueType, Units: units, Delay: delay}
	}
	unhealthy := item("unhealthy", "Container {#CONTAINER}: gezondheidscontrole faalt", "unsigned", "", "1m")
	// A counter that starts again at 0 when the container is made anew:
	// kept as the change.
	restarts := item("restarts", "Container {#CONTAINER}: automatische herstarts", "unsigned", "", "1m")
	restarts.Preprocessing = []Step{{Type: "SIMPLE_CHANGE", Parameters: []string{}}}
	// Every problem shows what the container does now.
	state := " and info(" + k("state") + ")"
	const ageMax = "{$CONTAINER.IMAGE.AGE.MAX:\"{#CONTAINER}\"}"
	return shippedTemplate{
		input: TemplateInput{Name: TemplateContainers,
			Description: "De Docker-containers van een node met de ClusterForge-agent, elk apart: de toestand, het image, de gezondheidscontrole, de automatische herstarts, een proces dat de kernel stopte wegens geheugentekort en de leeftijd van het image. De template \"ClusterForge Linux-node\" telt al wat er op de node mis is en geeft het alarm; deze template geeft elke container zijn eigen waarden met hun geschiedenis. De regels zijn informatief, zodat niets twee keer een melding geeft. De template is nergens aan gekoppeld: koppel de template aan de nodes, het cluster of de soort node waarvan je de containers wilt volgen.",
			Macros: []Macro{
				m("{$CONTAINER.IGNORE}", "^$", "Containers die de ontdekking overslaat (reguliere expressie op de naam); standaard geen"),
				m("{$CONTAINER.RESTARTS.MAX}", "3", "Automatische herstarts van één container in een kwartier; per container met een context, zoals {$CONTAINER.RESTARTS.MAX:\"web\"}"),
				m("{$CONTAINER.IMAGE.AGE.MAX}", "365d", "Tijd sinds het image van een container gebouwd is; per container met een context; 0 zet de regel uit"),
			}},
		rules: []DiscoveryRuleInput{
			{Key: "cf.docker.container.discovery", Name: "Docker-containers", Type: "agent", Delay: "10m", Lifetime: "1d",
				Description: "De containers die Docker op de node kent, ook de gestopte, bij hun naam. Een container die opnieuw gemaakt wordt onder dezelfde naam, zoals docker compose na een update doet, houdt zijn items en zijn geschiedenis. Containers voor één keer (docker run --rm, docker compose run) en de taken van een Swarm-dienst krijgen elke keer een andere naam en worden overgeslagen. Op een node zonder Docker vindt de regel niets.",
				Filter:      LLDFilter{EvalType: "AND", Conditions: []LLDCondition{{Macro: "{#CONTAINER}", Value: "{$CONTAINER.IGNORE}", Operator: "NOT_MATCHES_REGEX"}}},
				ItemPrototypes: []ItemInput{
					item("state", "Container {#CONTAINER}: toestand", "char", "", "1m"),
					item("image", "Container {#CONTAINER}: image", "char", "", "1h"),
					unhealthy,
					restarts,
					item("oom", "Container {#CONTAINER}: proces gestopt wegens geheugentekort", "unsigned", "", "1m"),
					item("image.age", "Container {#CONTAINER}: leeftijd van het image", "unsigned", "s", "1h"),
				},
				Overrides: []LLDOverride{
					{Name: "Een container zonder gezondheidscontrole", Step: 1,
						Filter:     LLDFilter{Conditions: []LLDCondition{{Macro: "{#HEALTHCHECK}", Value: "^0$"}}},
						Operations: append(leaveOut("item_prototype", unhealthy.Name), leaveOut("trigger_prototype", containerSick)...)},
				},
				TriggerPrototypes: []TriggerInput{
					trig(containerSick, "min("+k("unhealthy")+",5m)>0"+state, 1,
						"De container draait, maar zijn eigen gezondheidscontrole (healthcheck) faalt al 5 minuten. Het logboek van de container zegt waarom (docker logs), docker inspect toont de laatste uitslagen van de controle. De node meldt dit zelf met \"Container is niet gezond\"; deze trigger is informatief en toont per container hoe lang het duurde."),
					trig(containerLoop, "sum("+k("restarts")+",15m)>={$CONTAINER.RESTARTS.MAX:\"{#CONTAINER}\"}"+state, 1,
						"Docker startte de container in een kwartier meermaals opnieuw omdat hij telkens weer stopt. Het logboek van de container zegt waarom (docker logs). De node meldt dit zelf met \"Container blijft herstarten\"; deze trigger is informatief. Het aantal is een macro, per container met een context."),
					trig(containerOOM, "last("+k("oom")+")>0"+state, 1,
						"Docker meldt dat de kernel een proces van deze container stopte omdat het geheugen op was: dat van de container (zijn limiet) of dat van de node. Vanaf Docker 24 blijft dit staan tot de container opnieuw start, ook als alleen een hulpproces gestopt is en de container verder draait. Een container die Docker meteen herstart toont het maar even: dan zeggen zijn herstarts en \"Proces gestopt wegens geheugentekort (OOM)\" op de node het. Tot Docker 23 betekent het dat de container de vorige keer zo stopte, ook als hij intussen weer draait. Geef de container meer geheugen of zoek wat groeit."),
					trig(containerStale, "last("+k("image.age")+")>"+ageMax+" and "+ageMax+">0 and info("+k("image")+") and info("+k("image.age")+")", 1,
						"Het image waar de container op draait is langer dan de termijn geleden gebouwd: het krijgt geen updates meer, of de container is al die tijd niet bijgewerkt. Haal een nieuwer image op, of kies een image dat nog onderhouden wordt. De termijn is een macro, per container met een context; 0 zet de regel uit."),
				}},
		},
	}
}
