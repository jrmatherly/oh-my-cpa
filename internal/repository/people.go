package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
)

// personKeyPrefix keeps people in ui_preferences, which every backup includes. The preferences
// API serves an allowlist of keys, so it never returns one of these rows. They have their own
// SQL because a sign-in is not a changed preference and must not move PreferenceRevision.
const personKeyPrefix = "access_person_"

var _ access.PersonStore = (*Repository)(nil)

func (r *Repository) ListPeople(ctx context.Context) ([]access.Person, error) {
	rows, err := r.ReadSQL().QueryContext(ctx,
		`SELECT pref_key, pref_value FROM ui_preferences WHERE pref_key GLOB ?`, personKeyPrefix+"*")
	if err != nil {
		return nil, fmt.Errorf("list people: %w", err)
	}
	defer rows.Close()
	var people []access.Person
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, fmt.Errorf("scan person: %w", err)
		}
		var person access.Person
		if err := json.Unmarshal([]byte(value), &person); err != nil {
			// Skipping the row would make a disabled person look new, and let them sign in.
			return nil, fmt.Errorf("decode %s: %w", key, err)
		}
		people = append(people, person)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate people: %w", err)
	}
	return people, nil
}

func (r *Repository) PutPerson(ctx context.Context, person access.Person) error {
	value, err := json.Marshal(person)
	if err != nil {
		return fmt.Errorf("encode person: %w", err)
	}
	if _, err := r.SQL().ExecContext(ctx, `
		INSERT INTO ui_preferences (pref_key, pref_value, updated_at_ms)
		VALUES (?, ?, ?)
		ON CONFLICT(pref_key) DO UPDATE SET pref_value = excluded.pref_value, updated_at_ms = excluded.updated_at_ms`,
		personKeyPrefix+person.ID, string(value), time.Now().UnixMilli()); err != nil {
		return fmt.Errorf("write person: %w", err)
	}
	return nil
}

func (r *Repository) DeletePerson(ctx context.Context, id string) error {
	if _, err := r.SQL().ExecContext(ctx, `DELETE FROM ui_preferences WHERE pref_key = ?`, personKeyPrefix+id); err != nil {
		return fmt.Errorf("delete person: %w", err)
	}
	return nil
}
