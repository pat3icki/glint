-- name: SetActor :exec
UPDATE app_context SET current_user = ? WHERE id = 1;
