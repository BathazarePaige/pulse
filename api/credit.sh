#!/bin/sh
# How a credit was given before billing had credits: Pied Piper was promised
# its first month, so a line of minus twenty-nine dollars goes into billing's
# pending charges, by hand, as the database's owner, with no name and no
# reason. Don't: staff give credits through admin now. The organization's ID
# comes from its owner's session.
org=$(curl -s -b tmp/piedpiper.jar localhost:8080/v1/organization | jq -r .id)
docker compose exec -T postgres psql -q -U pulse -d billing -c "
    INSERT INTO pending_charges (tenant_id, subscription_id, description, amount, currency)
    SELECT tenant_id, id, 'First month free', -2900, 'USD' FROM subscriptions
    WHERE tenant_id = '$org'" -c "SELECT description, amount FROM pending_charges WHERE tenant_id = '$org'"
