package main

// userRowScanner is shared by sql.Row and sql.Rows so one mapper handles both query forms.
type userRowScanner interface{ Scan(...any) error }

// mapUser converts a PostgreSQL user row into the domain entity.
func mapUser(scanner userRowScanner) (User, error) {
	var result User
	err := scanner.Scan(&result.ID, &result.Email, &result.DisplayName, &result.Tier, &result.CreatedAt)
	return result, err
}
