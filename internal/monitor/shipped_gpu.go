package monitor

// gpuMacros are the limits for the graphics cards of a node.
func gpuMacros() []Macro {
	return []Macro{
		m("{$GPU.TEMP.MAX}", "85", "Hoogste temperatuur van een grafische kaart in °C, 5 minuten lang; per kaart met een context, zoals {$GPU.TEMP.MAX:\"0\"}"),
		m("{$GPU.LOST.CONTROL}", "1", "1 meldt een grafische kaart die de node niet meer ziet; 0 zet dat uit"),
	}
}

// gpuRule is the discovery of the graphics cards of a node, as its agent
// reports them from nvidia-smi. The machine a card sits in measures it; a
// container that borrows the card only says whether it still sees it, so
// one hot card is one alert, and a card that is gone weighs most where it
// sits. A card that went away is no longer discovered, and that is the
// point: its items stay for the lifetime of the rule, the agent keeps
// answering for them, and "not visible" raises the alert. tpl is the
// template the rule is part of.
func gpuRule(tpl string) DiscoveryRuleInput {
	key := func(what string) string { return "cf.gpu[{#GPUID}," + what + "]" }
	k := func(what string) string { return "/" + tpl + "/" + key(what) }
	item := func(what, name, valueType, units, delay string) ItemInput {
		return ItemInput{Key: key(what), Name: name, Type: "agent", ValueType: valueType, Units: units, Delay: delay}
	}
	const (
		lost = "GPU {#GPU} is niet meer zichtbaar"
		hot  = "GPU {#GPU}: temperatuur hoog"
	)
	// What only the machine that owns the card measures.
	own := []ItemInput{
		item("temperature", "GPU {#GPU}: temperatuur", "float", "°C", "1m"),
		item("util", "GPU {#GPU}: belasting", "float", "%", "1m"),
		item("memory.used", "GPU {#GPU}: geheugen in gebruik", "unsigned", "B", "1m"),
		item("memory.total", "GPU {#GPU}: geheugen", "unsigned", "B", "1h"),
		item("power", "GPU {#GPU}: verbruik", "float", "W", "1m"),
		item("users", "GPU {#GPU}: in gebruik door", "text", "", "1m"),
	}
	var ownNames []string
	for _, it := range own {
		ownNames = append(ownNames, it.Name)
	}
	return DiscoveryRuleInput{Key: "cf.gpu.discovery", Name: "Grafische kaarten", Type: "agent", Delay: "1h", Lifetime: "7d",
		Description: "De NVIDIA-kaarten die de node ziet, zoals nvidia-smi ze meldt. De machine waar een kaart in zit, meet ze: temperatuur, belasting, geheugen, verbruik en wie ze gebruikt. Een container die de kaart leent, meldt alleen of hij ze nog ziet. Een kaart die verdwijnt, blijft nog zeven dagen bewaakt.",
		ItemPrototypes: append([]ItemInput{
			item("visible", "GPU {#GPU}: zichtbaar", "unsigned", "", "1m"),
			item("state", "GPU {#GPU}: toestand", "char", "", "1m"),
		}, own...),
		Overrides: []LLDOverride{
			{Name: "Een container leent de kaart: de machine waar ze in zit, meet ze", Step: 1,
				Filter: LLDFilter{Conditions: []LLDCondition{{Macro: "{#GPUWHERE}", Value: "^container$"}}},
				Operations: append(append(leaveOut("item_prototype", ownNames...),
					leaveOut("trigger_prototype", hot)...),
					// Without the card one container does less; without it
					// on its own machine, all of them do.
					LLDOperation{Object: "trigger_prototype", Operator: "EQUAL", Value: lost, Severity: sev(3)})},
		},
		TriggerPrototypes: []TriggerInput{
			// No value is not "gone": without an answer of the agent the
			// rule waits, and an open problem stays.
			{Name: lost, Severity: sev(4), ManualClose: true, DependsOn: []string{},
				Expression:  "{$GPU.LOST.CONTROL}=1 and max(" + k("visible") + ",5m)=0 and info(" + k("state") + ")",
				Description: "De node zag deze kaart ({#GPUNAME}) en ziet ze al vijf minuten niet meer. De waarde is wat nvidia-smi erover zegt. Op de machine waar de kaart in zit (hoog), is de kaart of haar driver weg, vaak na een update van de kernel of van de driver: een herstart brengt ze meestal terug. In een container die de kaart leent (gemiddeld), past de NVIDIA-software meestal niet meer bij de driver van de host (Driver/library version mismatch): zet ze op dezelfde versie. Wat op de kaart rekent, zoals ondertiteling, upscaling of een taalmodel, werkt intussen niet of valt terug op de processor. Haalde je de kaart bewust weg? Sluit het probleem met de hand, of zet {$GPU.LOST.CONTROL} op 0. Na zeven dagen vergeet ClusterForge de kaart."},
			// Counted, not min(): a card that is gone has no temperature,
			// and its warning then closes instead of waiting for a value.
			trig(hot, "count("+k("temperature")+",5m,\"le\",{$GPU.TEMP.MAX:\"{#GPU}\"})=0 and count("+k("temperature")+",5m)>=3 and info("+k("temperature")+") and info("+k("users")+")", 2,
				"De kaart ({#GPUNAME}) is al vijf minuten warmer dan de drempel. Boven ongeveer 90 °C remt een kaart zichzelf af en duurt alles langer. De melding noemt wie de kaart gebruikt. Kijk naar stof en ventilatoren, en of twee taken tegelijk op de kaart rekenen. De drempel kan per host en per kaart met een macro-context, zoals {$GPU.TEMP.MAX:\"0\"}."),
		}}
}
