#!/bin/sh
# The page admin puts together for the organization $2, as $1 sees it: a line
# for each part, from the service that owns it. A part that's missing says so.
sh api/admin.sh "$1" GET "/v1/tenants/$2" | jq -r '
  .parts.organization as $o | .parts.billing as $b | .parts.trail as $t |
  "organization  \($o.organization.name // "?"), \($o.organization.state // "?")",
  "holds         \([$o.organization.holds[]?.kind] | join(", ") | if . == "" then "none" else . end)",
  "team          \([$o.members[]? | "\(.email) \(.role)"] | join(", "))",
  "plan          \($b.subscription.price_id // "?"), \($b.subscription.status // "?")",
  "invoices      \([$b.invoices[]? | "#\(.number) \(.status) \(.total.amount | tonumber / 100)"] | join(", "))",
  "credit left   \([$b.credits[]? | .left.amount | tonumber] | add // 0 | . / 100)",
  "trail         \([$t.entries[]? | .action] | .[0:4] | join(", "))",
  "missing       \(.missing | if length == 0 then "nothing" else join(", ") end)"'
