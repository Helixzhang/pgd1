#!/usr/bin/env bash
# App tokens the booking backend is configured with. One definition, two
# callers: scripts/backend-smoke.sh (local) and scripts/backend-cloud.sh (the
# container on Cloudflare), so a deployed run tests the same principals.
#
# The race token literal is a template whose last two characters are the racer
# index, so the six racers are smoke.token.c1..c6 and each maps to its own user.
# It is kept in single quotes here so the index survives; the loop below
# substitutes it deliberately.

BACKEND_TOKEN_A=smoke-token-a
BACKEND_TOKEN_B=smoke-token-b
BACKEND_RACE_TEMPLATE='smoke-token-c$i'
RACE_PREFIX=${BACKEND_RACE_TEMPLATE%'$i'}
# The six-way race sends one principal, so it uses the last of the six.
BACKEND_RACE_TOKEN=${RACE_PREFIX}6

APP_TOKENS_SPEC="$BACKEND_TOKEN_A:u-a,$BACKEND_TOKEN_B:u-b"
for i in 1 2 3 4 5 6; do
  APP_TOKENS_SPEC="$APP_TOKENS_SPEC,${RACE_PREFIX}$i:u-c$i"
done
