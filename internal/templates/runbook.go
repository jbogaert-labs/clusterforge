package templates

// Het draaiboek van een template: wat de documentatie in het hoofdstuk
// Draaiboek van elk cluster uit deze template zet, naast wat ClusterForge
// zelf weet (nodes, VIP's, diensten, back-ups, revisies). Het is gewone
// tekst; de documentatie maakt ze veilig, zodat ze nooit een link of HTML
// wordt. Commando's komen als codeblok. Er staan geen parameters in: het
// draaiboek noemt de adressen zelf uit de specificatie.

import (
	"errors"
	"fmt"
	"strings"
)

// Runbook is het draaiboek van een template. Alles is optioneel.
type Runbook struct {
	// About zegt in een paar zinnen wat het cluster doet en hoe het in
	// elkaar zit; leeg is de description van de template.
	About string `yaml:"about,omitempty"`
	// Restart zegt hoe je de app netjes herstart, zoals "alleen op de node
	// met het VIP".
	Restart string `yaml:"restart,omitempty"`
	// Failover zegt wat er bij een overname gebeurt en waar je op let.
	Failover string `yaml:"failover,omitempty"`
	// Backup zegt waar de app zijn eigen back-ups en kopieën zet, naast de
	// back-up van de VM in Proxmox.
	Backup string `yaml:"backup,omitempty"`
	// PreUpdate zegt in één zin welke back-up het recept vóór een nieuwe
	// versie zelf maakt en waar (backlog 291); het venster Toepassen toont
	// hem. Leeg: geen eigen back-up, alleen de snapshot vooraf.
	PreUpdate string `yaml:"pre_update,omitempty"`
	// Commands zijn de handigste commando's op een node.
	Commands []RunbookCommand `yaml:"commands,omitempty"`
	// Alarms zijn de bekendste alarmen van deze app, met wat je doet.
	Alarms []RunbookAlarm `yaml:"alarms,omitempty"`
}

// RunbookCommand is een commando op een node.
type RunbookCommand struct {
	Title string `yaml:"title"`
	Run   string `yaml:"run"`
	// On is vip (alleen op de node met het VIP), all (elke node) of leeg
	// (een node naar keuze).
	On string `yaml:"on,omitempty"`
}

// RunbookAlarm is een alarm met wat je doet.
type RunbookAlarm struct {
	// Alarm is de melding zoals je ze ziet, of een beschrijving ervan.
	Alarm string `yaml:"alarm"`
	// Do is wat je doet, in een paar zinnen.
	Do string `yaml:"do"`
	// Run is een commando om te beginnen; leeg zonder.
	Run string `yaml:"run,omitempty"`
}

const (
	maxRunbookText = 2000
	maxRunbookList = 30
)

// checkRunbook controleert het draaiboek bij het laden.
func (t *Template) checkRunbook() error {
	r := t.Runbook
	if r == nil {
		return nil
	}
	for name, s := range map[string]string{"about": r.About, "restart": r.Restart, "failover": r.Failover, "backup": r.Backup} {
		if len(s) > maxRunbookText {
			return fmt.Errorf("runbook: %s is langer dan %d tekens", name, maxRunbookText)
		}
	}
	if len(r.Commands) > maxRunbookList || len(r.Alarms) > maxRunbookList {
		return fmt.Errorf("runbook: hoogstens %d commando's en %d alarmen", maxRunbookList, maxRunbookList)
	}
	for i, c := range r.Commands {
		switch {
		case strings.TrimSpace(c.Title) == "" || strings.TrimSpace(c.Run) == "":
			return fmt.Errorf("runbook: commando %d heeft een title en een run", i+1)
		case c.On != "" && c.On != "vip" && c.On != "all":
			return fmt.Errorf("runbook: commando %s: on is vip, all of leeg", c.Title)
		case len(c.Run) > maxRunbookText:
			return fmt.Errorf("runbook: commando %s is te lang", c.Title)
		}
	}
	for i, a := range r.Alarms {
		if strings.TrimSpace(a.Alarm) == "" || strings.TrimSpace(a.Do) == "" {
			return fmt.Errorf("runbook: alarm %d heeft een alarm en een do", i+1)
		}
		if len(a.Do) > maxRunbookText || len(a.Run) > maxRunbookText {
			return errors.New("runbook: alarm " + a.Alarm + " is te lang")
		}
	}
	return nil
}
