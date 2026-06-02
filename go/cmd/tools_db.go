package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func openDBConn(ctx context.Context) (*pgx.Conn, error) {
	connStr := os.Getenv("DATABASE_URL")
	if connStr == "" {
		return nil, fmt.Errorf("DATABASE_URL is not set")
	}
	return pgx.Connect(ctx, connStr)
}

func toolSQLQuery(query, limitStr string) string {
	if query == "" {
		return "error: query is required"
	}
	if blocked, reason := sqlSafetyCheck(query); blocked {
		return "security block: " + reason
	}
	limit := 50
	if limitStr != "" {
		fmt.Sscanf(limitStr, "%d", &limit)
	}
	if limit > 500 {
		limit = 500
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	conn, err := openDBConn(ctx)
	if err != nil {
		return "error connecting: " + err.Error()
	}
	defer conn.Close(ctx)

	rows, err := conn.Query(ctx, query)
	if err != nil {
		return "error: " + err.Error()
	}
	defer rows.Close()

	fields := rows.FieldDescriptions()
	if len(fields) == 0 {
		// Non-SELECT (INSERT/UPDATE/DELETE etc.)
		rows.Close()
		tag := rows.CommandTag()
		return fmt.Sprintf("OK — %s", tag.String())
	}

	// Collect header names.
	headers := make([]string, len(fields))
	widths := make([]int, len(fields))
	for i, f := range fields {
		headers[i] = string(f.Name)
		widths[i] = len(headers[i])
	}

	// Collect rows.
	var data [][]string
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			continue
		}
		row := make([]string, len(vals))
		for i, v := range vals {
			row[i] = fmt.Sprintf("%v", v)
			if len(row[i]) > widths[i] {
				widths[i] = len(row[i])
			}
		}
		data = append(data, row)
		if len(data) >= limit {
			break
		}
	}

	// Format as aligned table.
	var sb strings.Builder
	sep := "+"
	for _, w := range widths {
		sep += strings.Repeat("-", w+2) + "+"
	}
	sb.WriteString(sep + "\n|")
	for i, h := range headers {
		sb.WriteString(fmt.Sprintf(" %-*s |", widths[i], h))
	}
	sb.WriteString("\n" + sep + "\n")
	for _, row := range data {
		sb.WriteString("|")
		for i, cell := range row {
			sb.WriteString(fmt.Sprintf(" %-*s |", widths[i], cell))
		}
		sb.WriteString("\n")
	}
	sb.WriteString(sep)
	if len(data) == limit {
		sb.WriteString(fmt.Sprintf("\n(showing first %d rows — use a smaller query or increase limit)", limit))
	} else {
		sb.WriteString(fmt.Sprintf("\n(%d row(s))", len(data)))
	}
	return sb.String()
}

func toolDBSchema(table string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	conn, err := openDBConn(ctx)
	if err != nil {
		return "error connecting: " + err.Error()
	}
	defer conn.Close(ctx)

	if table == "" {
		// List all tables in the public schema.
		rows, err := conn.Query(ctx,
			`SELECT table_name, table_type FROM information_schema.tables
			 WHERE table_schema = 'public' ORDER BY table_name`)
		if err != nil {
			return "error: " + err.Error()
		}
		defer rows.Close()
		var sb strings.Builder
		sb.WriteString("Tables in public schema:\n")
		for rows.Next() {
			var name, ttype string
			_ = rows.Scan(&name, &ttype)
			sb.WriteString(fmt.Sprintf("  %s (%s)\n", name, strings.ToLower(ttype)))
		}
		return strings.TrimSpace(sb.String())
	}

	// Show columns for the specified table.
	rows, err := conn.Query(ctx,
		`SELECT column_name, data_type, is_nullable, column_default
		 FROM information_schema.columns
		 WHERE table_schema = 'public' AND table_name = $1
		 ORDER BY ordinal_position`, table)
	if err != nil {
		return "error: " + err.Error()
	}
	defer rows.Close()

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Table: %s\n", table))
	sb.WriteString(strings.Repeat("-", 60) + "\n")
	sb.WriteString(fmt.Sprintf("%-25s %-20s %-10s %s\n", "column", "type", "nullable", "default"))
	sb.WriteString(strings.Repeat("-", 60) + "\n")
	found := false
	for rows.Next() {
		found = true
		var col, dtype, nullable string
		var def *string
		_ = rows.Scan(&col, &dtype, &nullable, &def)
		defStr := ""
		if def != nil {
			defStr = *def
		}
		sb.WriteString(fmt.Sprintf("%-25s %-20s %-10s %s\n", col, dtype, nullable, defStr))
	}
	if !found {
		return fmt.Sprintf("table %q not found in public schema", table)
	}
	return strings.TrimSpace(sb.String())
}
