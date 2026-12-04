package bookmarks

import "context"

func (r *Repository) SetFavorite(ctx context.Context, ownerID, id int64, favorite bool) error {
	query := `UPDATE bookmarks_bookmark SET is_favorite = ` + r.marker(1) +
		` WHERE owner_id = ` + r.marker(2) + ` AND id = ` + r.marker(3) + ` RETURNING id`
	var updatedID int64
	return r.db.QueryRowContext(ctx, query, favorite, ownerID, id).Scan(&updatedID)
}
