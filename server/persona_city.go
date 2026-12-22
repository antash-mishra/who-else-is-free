package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A persona's city is optional free text the operator types.

const personaCityMaxLength = 60

var (
	ErrPersonaCityTooLong = errors.New("city is too long")
	ErrPersonaCityControl = errors.New("city has control characters")
)

// normalizePersonaCity trims the city and collapses inner whitespace, then
// checks what is left. The length is counted in characters.
func normalizePersonaCity(value string) (string, error) {
	city := strings.Join(strings.Fields(value), " ")
	if utf8.RuneCountInString(city) > personaCityMaxLength {
		return "", fmt.Errorf("%w: keep it to %d characters or fewer", ErrPersonaCityTooLong, personaCityMaxLength)
	}
	if strings.ContainsFunc(city, unicode.IsControl) {
		return "", ErrPersonaCityControl
	}
	return city, nil
}

// resolvePersonaCity is the spelling to store for a city: the one the operator's
// active personas already use, ignoring case, else the normalised input.
// SQLite's LOWER only folds ASCII, so the comparison happens here.
func resolvePersonaCity(ctx context.Context, tx *sql.Tx, managerID int64, value string) (string, error) {
	city, err := normalizePersonaCity(value)
	if err != nil || city == "" {
		return "", err
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT mp.city_tag
		FROM managed_personas mp
		JOIN users u ON u.id = mp.persona_user_id
		WHERE mp.manager_user_id = ? AND mp.retired_at IS NULL
		ORDER BY mp.created_at, mp.persona_user_id;
	`, managerID)
	if err != nil {
		return "", fmt.Errorf("list persona cities: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var existing string
		if err := rows.Scan(&existing); err != nil {
			return "", fmt.Errorf("scan persona city: %w", err)
		}
		if strings.EqualFold(existing, city) {
			return existing, nil
		}
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("list persona cities: %w", err)
	}
	return city, nil
}

// personaCityList is the distinct cities of these personas, sorted ignoring
// case. It is never nil, so it marshals as [].
func personaCityList(personas []PersonaSummary) []string {
	cities := []string{}
	for _, persona := range personas {
		same := func(city string) bool { return strings.EqualFold(city, persona.City) }
		if persona.City != "" && !slices.ContainsFunc(cities, same) {
			cities = append(cities, persona.City)
		}
	}
	slices.SortFunc(cities, func(a, b string) int {
		return strings.Compare(strings.ToLower(a), strings.ToLower(b))
	})
	return cities
}
