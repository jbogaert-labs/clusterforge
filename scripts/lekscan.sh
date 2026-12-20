#!/bin/sh
# Lekscan voor de publieke repo (jbogaert-labs/clusterforge is sinds 20/12 de
# bron; er is geen aparte exportstap meer die interne bestanden wegfiltert).
#
# Drie controles, elk een fout in CI:
#   1. Interne paden: bestanden die nooit in deze repo horen (.publicignore).
#   2. Interne adressen en eigen domeinen: per bestand mag het aantal regels met
#      192.168.x.x, 172.16-31.x.x of *.jbogaert.be niet stijgen t.o.v.
#      .lekscan-baseline. Nieuwe code gebruikt 10.42.x / 192.0.2.x / example.com
#      of een parameter. Valt een getal, werk dan de baseline bij (--update).
#   3. Geheimen: dat doet gitleaks (zie .gitleaks.toml en ci.yml).
#
#   scripts/lekscan.sh            controleren
#   scripts/lekscan.sh -v         elke nieuwe vondst met bestand:regel tonen
#   scripts/lekscan.sh --update   baseline opnieuw schrijven (alleen na opschonen)
set -eu
cd "$(git rev-parse --show-toplevel)"
MODE=check
case "${1:-}" in
  -v) MODE=verbose ;;
  --update) MODE=update ;;
esac

PATTERN='192\.168\.[0-9]{1,3}\.[0-9]{1,3}|172\.(1[6-9]|2[0-9]|3[01])\.[0-9]{1,3}\.[0-9]{1,3}|[A-Za-z0-9-]+\.jbogaert\.be'
# Publiek en bedoeld: de documentatiesite en de installatie-URL.
PUBLIC='docs\.jbogaert\.be'
BASE=.lekscan-baseline
fail=0

# 1. Interne paden
if [ -f .publicignore ]; then
  bad=$(grep -vE '^\s*(#|$)' .publicignore | while IFS= read -r p; do
    p=${p#/}
    git ls-files -- "$p" ":(glob)**/$p" 2>/dev/null
  done | sort -u)
  if [ -n "$bad" ]; then
    echo "FOUT: interne bestanden in de repo (zie .publicignore):"
    printf '  %s\n' $bad
    fail=1
  fi
fi

# 2. Adressen en domeinen, geteld per bestand
counts=$(mktemp)
git ls-files -z | grep -zvE '(^|/)(pnpm-lock\.yaml|go\.sum)$|\.(png|jpg|jpeg|gif|ico|pdf|woff2?)$|^\.lekscan-baseline$|^scripts/lekscan\.sh$' |
  xargs -0 grep -cIE -- "$PATTERN" 2>/dev/null |
  while IFS= read -r line; do
    f=${line%:*}; n=${line##*:}
    [ "$n" = 0 ] && continue
    # regels die alleen publieke domeinen bevatten tellen niet mee
    n=$(grep -IE -- "$PATTERN" "$f" | sed -E "s/$PUBLIC//g" | grep -cE -- "$PATTERN" || true)
    [ "$n" = 0 ] || printf '%s %s\n' "$n" "$f"
  done | sort -k2 > "$counts"

if [ "$MODE" = update ]; then
  {
    echo "# Gegenereerd door scripts/lekscan.sh --update. Aantal regels per bestand met"
    echo "# interne adressen of eigen domeinen. Mag alleen dalen."
    cat "$counts"
  } > "$BASE"
  echo "baseline bijgewerkt: $(wc -l < "$counts") bestanden, $(awk '{s+=$1} END {print s+0}' "$counts") regels"
  rm -f "$counts"
  exit "$fail"
fi

[ -f "$BASE" ] || : > "$BASE"
over=$(awk 'NR==FNR { if ($0 !~ /^#/) b[$2]=$1; next }
            { if (!($2 in b) || $1 > b[$2]) printf "%s (%d, toegestaan %d)\n", $2, $1, b[$2]+0 }' "$BASE" "$counts")
if [ -n "$over" ]; then
  echo "FOUT: nieuwe interne adressen of eigen domeinen (gebruik 10.42.x, 192.0.2.x, example.com of een parameter):"
  printf '%s\n' "$over" | sed 's/^/  /'
  if [ "$MODE" = verbose ]; then
    printf '%s\n' "$over" | cut -d' ' -f1 | while IFS= read -r f; do
      grep -nIE -- "$PATTERN" "$f" | sed "s|^|  $f:|" | cut -c1-200
    done
  fi
  fail=1
fi
lower=$(awk 'NR==FNR { if ($0 !~ /^#/) c[$2]=$1; next }
             $0 !~ /^#/ { if (!($2 in c) || c[$2] < $1) n++ } END { print n+0 }' "$counts" "$BASE")
total=$(awk '{s+=$1} END {print s+0}' "$counts")
echo "lekscan: $total regels in $(wc -l < "$counts") bestanden; $lower bestand(en) onder de baseline (scripts/lekscan.sh --update om vast te leggen)"
rm -f "$counts"
exit "$fail"
