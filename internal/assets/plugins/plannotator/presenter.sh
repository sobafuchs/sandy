#!/bin/sh
set -eu

input=$(cat)
action=$(printf '%s\n' "$input" | sed -n 's/.*"action"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p')

if [ "$action" = "present" ]; then
  url=$(printf '%s\n' "$input" | sed -n 's/.*"url"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p')
  if [ -n "$url" ] && [ -d /run/plannotator-browser ]; then
    tmp="/run/plannotator-browser/.present.$$"
    printf '%s\n' "$url" > "$tmp"
    mv "$tmp" "/run/plannotator-browser/url.$$"
  fi
  printf '%s\n' '{"protocol":1,"ok":true,"handle":"browser"}'
else
  printf '%s\n' '{"protocol":1,"ok":true}'
fi
