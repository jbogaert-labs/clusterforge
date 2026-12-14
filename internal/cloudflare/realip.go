package cloudflare

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
)

// De real_ip van NPM. NPM zet in zijn nginx.conf (http) zelf
// real_ip_header X-Real-IP; een tweede real_ip_header in http zou nginx -t
// breken ("is duplicate"). Daarom staat de config van ClusterForge in
// /data/nginx/custom/server_proxy.conf, die NPM in elke proxy host
// (server) insluit: daar vervangen set_real_ip_from en real_ip_header die
// van http. Alleen de reeksen van Cloudflare zijn vertrouwd: een
// CF-Connecting-IP van een ander adres (LAN, een aanvaller rechtstreeks)
// telt niet. Het blok staat tussen markeringen; de rest van het bestand
// blijft zoals het is.
const (
	MarkBegin = "# >>> ClusterForge cloudflare-realip"
	MarkEnd   = "# <<< ClusterForge cloudflare-realip"
	// Header is waar Cloudflare het echte client-IP zet.
	Header = "CF-Connecting-IP"
)

// RealIPConf is het blok voor server_proxy.conf.
func RealIPConf(r Ranges) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (beheerd door ClusterForge, plugin cloudflare; niet met de hand aanpassen)\n", MarkBegin)
	b.WriteString("# WAN 80/443 komt alleen van Cloudflare: het echte client-IP staat in CF-Connecting-IP.\n")
	for _, n := range r.All() {
		fmt.Fprintf(&b, "set_real_ip_from %s;\n", n)
	}
	fmt.Fprintf(&b, "real_ip_header %s;\n", Header)
	b.WriteString(MarkEnd + "\n")
	return b.String()
}

// Hash is de vingerafdruk van een blok ("" = weghalen).
func Hash(conf string) string {
	if conf == "" {
		return ""
	}
	h := sha256.Sum256([]byte(conf))
	return hex.EncodeToString(h[:8])
}

// RealIPScript zet het blok op een NPM-node (conf leeg = weghalen). Het
// zoekt de map /data van de NPM-container (of /opt/cf-npm/data van de
// template), schrijft server_proxy.conf, en als NPM hier draait: nginx -t
// in de container, bij een fout de vorige inhoud terug, anders herladen.
// Op een node waar NPM stilstaat (standby) volstaat het bestand; de sync
// NPM-configuratie brengt dezelfde inhoud mee.
func RealIPScript(conf string) string {
	enc := base64.StdEncoding.EncodeToString([]byte(conf))
	return `set -u
B='` + MarkBegin + `'
E='` + MarkEnd + `'
CONF_B64='` + enc + `'
ctr=$(docker ps --format '{{.Names}} {{.Image}}' 2>/dev/null | awk '$2 ~ /nginx-proxy-manager/ {print $1; exit}')
data=""
if [ -n "$ctr" ]; then
  data=$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/data"}}{{.Source}}{{end}}{{end}}' "$ctr" 2>/dev/null || true)
fi
if [ -z "$data" ] && [ -d /opt/cf-npm/data ]; then data=/opt/cf-npm/data; fi
if [ -z "$data" ] || [ ! -d "$data" ]; then echo "CFRI skip geen NPM-data op deze node"; exit 0; fi
dir="$data/nginx/custom"
f="$dir/server_proxy.conf"
new=$(mktemp)
if [ -f "$f" ]; then
  awk -v b="$B" -v e="$E" 'index($0,b)==1{skip=1;next} index($0,e)==1{skip=0;next} !skip' "$f" > "$new"
fi
if [ -n "$CONF_B64" ]; then printf '%s' "$CONF_B64" | base64 -d >> "$new"; fi
if [ -f "$f" ] && cmp -s "$f" "$new"; then rm -f "$new"; echo "CFRI ok ongewijzigd"; exit 0; fi
if [ ! -f "$f" ] && [ ! -s "$new" ]; then rm -f "$new"; echo "CFRI ok niets te doen"; exit 0; fi
mkdir -p "$dir"
bak=""
if [ -f "$f" ]; then bak="$f.cf-bak"; cp -a "$f" "$bak"; fi
cat "$new" > "$f"
rm -f "$new"
if [ ! -s "$f" ]; then rm -f "$f"; fi
if [ -n "$ctr" ]; then
  if ! out=$(docker exec "$ctr" nginx -t 2>&1); then
    if [ -n "$bak" ]; then cat "$bak" > "$f"; else rm -f "$f"; fi
    printf '%s\n' "$out" | tail -n 5
    echo "CFRI fout nginx -t faalt met de nieuwe config; de vorige inhoud staat terug"
    exit 1
  fi
  docker exec "$ctr" nginx -s reload
  echo "CFRI ok herladen in $ctr"
else
  echo "CFRI ok geschreven (NPM draait hier niet)"
fi
`
}
