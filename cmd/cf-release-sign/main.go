// cf-release-sign ondertekent de cf-agent-binaries met minisign.
//
//	cf-release-sign keygen -out cf-agent-signing
//	    maakt cf-agent-signing.key (geheim, zonder wachtwoord) en
//	    cf-agent-signing.pub. De inhoud van .key gaat als geheim
//	    CF_AGENT_SIGNING_KEY in GitHub (Settings → Secrets and variables →
//	    Actions); bewaar hem daarnaast offline en wis de lokale kopie.
//
//	cf-release-sign agents -dir /out/agents -version v0.9.0 [-require]
//	    schrijft cf-agent.manifest en, met de sleutel in CF_AGENT_SIGNING_KEY
//	    (en CF_AGENT_SIGNING_PASSWORD bij een sleutel van minisign -G met
//	    wachtwoord), cf-agent.manifest.minisig en minisign.pub. Zonder
//	    sleutel blijft het bij het manifest, behalve met -require.
//
//	cf-release-sign verify -dir /out/agents [-pubkey RW...]
//	    controleert handtekening en binaries.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/Jonasz1996/clusterforge/internal/agentdist"
	"github.com/Jonasz1996/clusterforge/internal/minisign"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "keygen":
		err = keygen(os.Args[2:])
	case "agents":
		err = agents(os.Args[2:])
	case "verify":
		err = verify(os.Args[2:])
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "cf-release-sign:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "gebruik: cf-release-sign keygen -out NAAM | agents -dir MAP -version V [-require] | verify -dir MAP [-pubkey SLEUTEL]")
	os.Exit(2)
}

func keygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ExitOnError)
	out := fs.String("out", "cf-agent-signing", "naam zonder extensie")
	_ = fs.Parse(args)
	if _, err := os.Stat(*out + ".key"); err == nil {
		return fmt.Errorf("%s.key bestaat al; die overschrijf ik niet", *out)
	}
	k, err := minisign.GenerateKey()
	if err != nil {
		return err
	}
	if err := os.WriteFile(*out+".key", k.File(), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(*out+".pub", k.Public().File(), 0o644); err != nil {
		return err
	}
	fmt.Printf("geheime sleutel: %s.key (inhoud als GitHub-geheim CF_AGENT_SIGNING_KEY)\n", *out)
	fmt.Printf("publieke sleutel: %s.pub\n%s\n", *out, k.Public().String())
	return nil
}

func agents(args []string) error {
	fs := flag.NewFlagSet("agents", flag.ExitOnError)
	dir := fs.String("dir", "", "map met de binaries")
	version := fs.String("version", "", "versie van de agents")
	require := fs.Bool("require", false, "fout als er geen sleutel is")
	_ = fs.Parse(args)
	if *dir == "" || *version == "" {
		usage()
	}
	secret := os.Getenv("CF_AGENT_SIGNING_KEY")
	if secret == "" {
		if *require {
			return errors.New("CF_AGENT_SIGNING_KEY is leeg; een release moet ondertekend zijn")
		}
		raw, err := agentdist.BuildManifest(*dir, *version)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "let op: geen CF_AGENT_SIGNING_KEY; agents NIET ondertekend (alleen sha256)")
		return os.WriteFile(*dir+"/"+agentdist.ManifestName, raw, 0o644)
	}
	key, err := minisign.ParsePrivateKey(secret, os.Getenv("CF_AGENT_SIGNING_PASSWORD"))
	if err != nil {
		return err
	}
	m, err := agentdist.SignManifest(*dir, *version, key)
	if err != nil {
		return err
	}
	// Meteen nakijken zoals de server en install.sh het doen.
	if _, err := agentdist.VerifyDir(*dir, ""); err != nil {
		return fmt.Errorf("controle na het ondertekenen: %w", err)
	}
	fmt.Printf("agents %s ondertekend met sleutel %s (%d binaries)\n", m.Version, key.Public().ID(), len(m.SHA256))
	return nil
}

func verify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ExitOnError)
	dir := fs.String("dir", "", "map met de binaries")
	pub := fs.String("pubkey", "", "publieke sleutel (standaard minisign.pub in de map)")
	_ = fs.Parse(args)
	if *dir == "" {
		usage()
	}
	m, err := agentdist.VerifyDir(*dir, *pub)
	if err != nil {
		return err
	}
	fmt.Printf("ok: agents %s (protocol %d), %d binaries kloppen met de handtekening\n", m.Version, m.Protocol, len(m.SHA256))
	return nil
}
