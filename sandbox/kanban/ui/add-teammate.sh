#!/bin/sh
# Test helper: puts one person on another's team. VOF can't do this yet.
# Usage: ./add-teammate.sh new-person@example.com team-member@example.com
set -e
[ $# -eq 2 ] || { echo "usage: $0 new-email member-email" >&2; exit 1; }
echo "UPDATE users SET team_id = (SELECT team_id FROM users WHERE lower(email) = lower(:'member'))
      WHERE lower(email) = lower(:'joiner');" |
  docker exec -i vof-kanban-db psql -U postgres -v joiner="$1" -v member="$2"
