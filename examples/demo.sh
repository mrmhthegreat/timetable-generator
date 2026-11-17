#!/usr/bin/env bash
# A tour of the API. Start the server first (go run ./cmd/timetable), then: ./examples/demo.sh
# Needs curl and jq.  If you started it with ADMIN_KEY=secret, run:  KEY=secret ./examples/demo.sh
set -euo pipefail
cd "$(dirname "$0")"
B=${BASE:-http://localhost:8080}; A=$B/api
H=(-H 'Content-Type: application/json'); [ -n "${KEY:-}" ] && H+=(-H "X-API-Key: $KEY")
call() { curl -sf "${H[@]}" -X "$1" "$A$2" ${3:+-d "$3"}; }

echo "== A school, from the 'school' preset =="
OUT=$(call POST /institutions '{"name":"Demo School","kind":"school","meta":{"Principal":"Ms Noor","Prepared by":"Office"}}')
S=$(echo "$OUT" | jq .institution.id); echo "school id $S   ${KEY:+(its own tenant key: $(echo "$OUT" | jq -r .api_key))}"
for r in "Room 1" "Room 2" "Room 3"; do call POST /institutions/$S/rooms "{\"name\":\"$r\"}" >/dev/null; done

echo "== Import the whole school from a CSV (semicolons, 'Periods Per Week' columns: all detected) =="
curl -sf "${H[@]}" -X POST "$A/institutions/$S/import/csv?dry_run=true" --data-binary @school.csv | jq -c '{rows,lessons_created,columns}'
curl -sf "${H[@]}" -X POST "$A/institutions/$S/import/csv"              --data-binary @school.csv | jq -c '{rows,lessons_created}'

echo "== Ms Khan never teaches Monday morning (periods 1-2) =="
T=$(call GET /institutions/$S/teachers | jq '.[] | select(.name=="Ms Khan") | .id')
call PUT /institutions/$S/unavailable/teacher/$T '{"slots":[{"day":0,"period":0},{"day":0,"period":1}]}' >/dev/null

echo "== Generate =="
call POST /institutions/$S/precheck | jq -c .
R=$(call POST /institutions/$S/generate '{"timeout_seconds":15}' | jq .id)
for _ in $(seq 1 60); do ST=$(call GET /institutions/$S/runs/$R | jq -r .status); [ "$ST" != queued ] && [ "$ST" != running ] && break; sleep 0.5; done
call GET /institutions/$S/runs/$R | jq -c '{status,placed,total}'
call GET /institutions/$S/runs/$R/validate | jq -c .
[ "$ST" = done ] && call POST /institutions/$S/runs/$R/approve '{"approved_by":"Ms Noor","effective_from":"1 Sep 2026"}' | jq -c .

echo
echo "== Hand-editing: copy the run, ask where a session can go, move it =="
CP=$(call POST /institutions/$S/runs/$R/copy | jq .id)
E=$(call GET /institutions/$S/runs/$CP/entries | jq '.[0].id')
call GET /institutions/$S/runs/$CP/entries/$E/alternatives | jq -c '.[0:3][] | {day_name, period: (.start+1), room_name, rule_breaks}'
ALT=$(call GET /institutions/$S/runs/$CP/entries/$E/alternatives | jq -c '.[0]')
call POST /institutions/$S/runs/$CP/edits "{\"edits\":[{\"op\":\"move\",\"entry_id\":$E,\"day\":$(echo "$ALT" | jq .day),\"start\":$(echo "$ALT" | jq .start)}]}" | jq -c '{status: .run.status, warnings}'
echo "   (a move that causes a clash is refused with the reason; one that only bends a rule needs \"force\": true)"

echo "== Download =="
curl -sf "${H[@]}" "$A/institutions/$S/export?format=pdf&scope=groups&run=$CP"  -o /tmp/demo-school.pdf  && echo "   /tmp/demo-school.pdf"
curl -sf "${H[@]}" "$A/institutions/$S/export?format=xlsx&scope=teachers&run=$CP" -o /tmp/demo-school.xlsx && echo "   /tmp/demo-school.xlsx"

echo
echo "== A university department, from the 'university' preset + the template CSV =="
U=$(call POST /institutions '{"name":"CS Department","kind":"university","meta":{"HOD":"Dr Hassaan Ahmad"}}' | jq .institution.id)
for r in "Room 1" "Room 2" "Room 3"; do call POST /institutions/$U/rooms "{\"name\":\"$r\"}" >/dev/null; done
call POST /institutions/$U/rooms '{"name":"Lab 1","kind":"lab"}' >/dev/null
curl -sf "${H[@]}" -X POST "$A/institutions/$U/import/csv?department=CS%20DEPARTMENT" --data-binary @university.csv | jq -c '{rows,skipped_other_department,lessons_created}'
# a second bell schedule for the same periods (any name you like): shown with ?profile=ramadan
call PUT /institutions/$U/periods '{"periods":[
 {"label":"1","start":"08:30","end":"10:00","times":{"ramadan":{"start":"08:30","end":"09:30"}}},
 {"label":"2","start":"10:00","end":"11:30","times":{"ramadan":{"start":"09:30","end":"10:30"}}},
 {"label":"3","start":"11:30","end":"13:00","times":{"ramadan":{"start":"10:30","end":"11:30"}}},
 {"label":"4","start":"13:00","end":"14:30","times":{"ramadan":{"start":"11:30","end":"12:30"}}},
 {"label":"5","start":"14:30","end":"16:30","times":{"ramadan":{"start":"12:30","end":"14:00"}}}]}' >/dev/null
R=$(call POST /institutions/$U/generate '{"timeout_seconds":15}' | jq .id); sleep 1
call GET /institutions/$U/runs/$R | jq -c '{status,placed,total}'

echo
echo "Open:  $B/i/$S   and   $B/i/$U        (try  $B/i/$U/view?type=all&profile=ramadan )"
