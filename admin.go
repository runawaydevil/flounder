package main

// Commands for administering your instance
// reset user password -> generate link
// delete user

// Run some scripts to setup your instance

import (
	"fmt"
	"log"

	"golang.org/x/crypto/bcrypt"
)

func makeAdmin(username string) error {
	_, err := DB.Exec("UPDATE user SET admin = true WHERE username = $1", username)
	if err != nil {
		return err
	}
	log.Println("Made admin user", username)
	return nil
}

func setPassword(username string, newPass []byte) error { // TODO rm code dup
	hashedPassword, err := bcrypt.GenerateFromPassword(newPass, 8)
	if err != nil {
		return err
	}
	_, err = DB.Exec("UPDATE user SET password_hash = ? WHERE username = ?", hashedPassword, username)
	if err != nil {
		return err
	}
	return nil
}

func activateUser(userID int) error {
	_, err := DB.Exec("UPDATE user SET active = true WHERE id = ?", userID)
	if err != nil {
		// TODO verify 1 row updated
		return err
	}
	baseIndex := fmt.Sprintf("# Welcome to Flounder!\n\n") +
		`## About
Welcome to an ultra-lightweight platform for making and sharing small sites. You can get started by editing this page -- remove this content and replace it with whatever you like! It will be live at <your-name>.flounder.online -- You can go there right now to see what this page currently looks like. Here is a link to a page which will give you more information about using this site:
=> //admin.flounder.online

And here's a guide to the text format that this site uses to create pages. These pages are converted into HTML so they can be displayed in a web browser.
=> //admin.flounder.online/gemini_text_guide.gmi

Have fun!`
	return saveFile(userID, "index.gmi", []byte(baseIndex))
}

func renameUser(oldUsername string, newUsername string) error {
	err := isOkUsername(newUsername)
	if err != nil {
		return err
	}
	res, err := DB.Exec("UPDATE user set username = ? WHERE username = ?", newUsername, oldUsername)
	if err != nil {
		return err
	}
	rowsAffected, err := res.RowsAffected()
	if rowsAffected != 1 {
		return fmt.Errorf("No User updated %s %s", oldUsername, newUsername)
	} else if err != nil {
		return err
	}
	return nil
}

func deleteUser(userID int) error {
	_, err := DB.Exec("DELETE FROM user WHERE id = $1", userID)
	return err
	// TODO delete files -- but do this as a cleanup job I think
}
