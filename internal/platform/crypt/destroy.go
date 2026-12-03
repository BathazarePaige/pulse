package crypt

import (
	"context"
	"uuid"
)

// Destroy deletes every data key a tenant has. From then on, whatever was
// sealed with them is noise: here, in a replica, and in every backup.
func (k *Keys) Destroy(ctx context.Context, tenant uuid.UUID) (int64, error) {
	tag, err := k.db.Exec(ctx, "DELETE FROM data_keys WHERE tenant_id = $1", tenant)
	k.forget(tenant)
	return tag.RowsAffected(), err
}
