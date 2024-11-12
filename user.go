package main

type User struct {
	ID            int
	Username      string
	Email         string
	Active        bool
	Admin         bool
	CreatedAt     int64 // timestamp
	Reference     string
	Domain        string
	DomainEnabled bool
}

func getUserByName(username string) (*User, error) {
	var user User
	row := DB.QueryRow(`SELECT id, username, email, active, admin, created_at, reference, domain, domain_enabled from user WHERE username = ?`, username)
	err := row.Scan(&user.ID, &user.Username, &user.Email, &user.Active, &user.Admin, &user.CreatedAt, &user.Reference, &user.Domain, &user.DomainEnabled)
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func getUsers() ([]User, error) {
	rows, err := DB.Query(`SELECT username, email, active, admin, created_at, reference, domain from user ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	var users []User
	for rows.Next() {
		var user User
		err = rows.Scan(&user.Username, &user.Email, &user.Active, &user.Admin, &user.CreatedAt, &user.Reference, &user.Domain)
		if err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	return users, nil
}
