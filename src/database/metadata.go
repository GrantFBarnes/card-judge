package database

import (
	"database/sql"
	"errors"
	"log"
)

func GetBackupLastGameDate() (sql.NullTime, error) {
	var lastGameDate sql.NullTime

	sqlString := `
		SELECT
			MAX(LW.CREATED_ON_DATE)
		FROM LOG_WIN AS LW
		WHERE LW.CREATED_ON_DATE < (
			SELECT
				COALESCE(T.CREATE_TIME, NOW(6))
			FROM INFORMATION_SCHEMA.TABLES AS T
			WHERE T.TABLE_SCHEMA = DATABASE()
				AND T.TABLE_NAME = 'LOG_WIN'
		)
	`
	rows, err := query(sqlString)
	if err != nil {
		return lastGameDate, err
	}
	defer rows.Close()

	for rows.Next() {
		if err := rows.Scan(&lastGameDate); err != nil {
			log.Println(err)
			return lastGameDate, errors.New("failed to scan row in query results")
		}
	}

	return lastGameDate, nil
}
