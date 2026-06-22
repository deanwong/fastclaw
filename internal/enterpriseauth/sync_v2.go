package enterpriseauth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type directoryEmployeeV2 struct {
	Workcode       string
	DisplayName    string
	DepartmentCode string
	DepartmentName string
	Duty           string
	Email          string
	RemoveTag      sql.NullInt64
	EmployeeType   string
	Title          string
}

func loadDirectoryEmployeesV2(ctx context.Context, src SyncSource) ([]syncEmployee, error) {
	rows, err := src.QueryContext(ctx, `SELECT
		COALESCE("username", ''), COALESCE("realname", ''), COALESCE("resid", ''), COALESCE("department", ''),
		COALESCE("duty", ''), COALESCE("email", ''), "remove_tag", COALESCE("emptype", ''), COALESCE("title", '')
		FROM ht_employee_info
		ORDER BY "username"`)
	if err != nil {
		return nil, fmt.Errorf("enterpriseauth.loadDirectoryEmployeesV2: query source employees: %w", err)
	}
	defer rows.Close()

	var out []syncEmployee
	for rows.Next() {
		var rec directoryEmployeeV2
		if err := rows.Scan(
			&rec.Workcode,
			&rec.DisplayName,
			&rec.DepartmentCode,
			&rec.DepartmentName,
			&rec.Duty,
			&rec.Email,
			&rec.RemoveTag,
			&rec.EmployeeType,
			&rec.Title,
		); err != nil {
			return nil, fmt.Errorf("enterpriseauth.loadDirectoryEmployeesV2: scan source employee: %w", err)
		}
		rec.Workcode = strings.TrimSpace(rec.Workcode)
		if rec.Workcode == "" {
			return nil, errors.New("enterpriseauth.loadDirectoryEmployeesV2: source employee row has empty username")
		}
		rec.DisplayName = strings.TrimSpace(rec.DisplayName)
		rec.DepartmentCode = strings.TrimSpace(rec.DepartmentCode)
		rec.DepartmentName = strings.TrimSpace(rec.DepartmentName)
		rec.Duty = strings.TrimSpace(rec.Duty)
		rec.Email = strings.TrimSpace(rec.Email)
		rec.EmployeeType = strings.TrimSpace(rec.EmployeeType)
		rec.Title = strings.TrimSpace(rec.Title)

		profileJSON, err := buildProfileJSONV2(rec)
		if err != nil {
			return nil, fmt.Errorf("enterpriseauth.loadDirectoryEmployeesV2: build profile for workcode %q: %w", rec.Workcode, err)
		}
		out = append(out, syncEmployee{
			Workcode:       rec.Workcode,
			DisplayName:    rec.DisplayName,
			DepartmentCode: rec.DepartmentCode,
			DepartmentName: rec.DepartmentName,
			Duty:           rec.Duty,
			Email:          rec.Email,
			Status:         statusFromRemoveTag(rec.RemoveTag),
			ProfileJSON:    profileJSON,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("enterpriseauth.loadDirectoryEmployeesV2: iterate source employees: %w", err)
	}
	return out, nil
}

func buildProfileJSONV2(employee directoryEmployeeV2) (string, error) {
	type employeeProfile struct {
		Workcode       string `json:"workcode"`
		DisplayName    string `json:"displayName,omitempty"`
		DepartmentCode string `json:"departmentCode,omitempty"`
		DepartmentName string `json:"departmentName,omitempty"`
		Duty           string `json:"duty,omitempty"`
		Title          string `json:"title,omitempty"`
		Email          string `json:"email,omitempty"`
		EmployeeType   string `json:"employeeType,omitempty"`
		Active         bool   `json:"active"`
	}
	profile := struct {
		Employee employeeProfile `json:"employee"`
	}{
		Employee: employeeProfile{
			Workcode:       employee.Workcode,
			DisplayName:    employee.DisplayName,
			DepartmentCode: employee.DepartmentCode,
			DepartmentName: employee.DepartmentName,
			Duty:           employee.Duty,
			Title:          employee.Title,
			Email:          employee.Email,
			EmployeeType:   employee.EmployeeType,
			Active:         isActiveFlag(employee.RemoveTag),
		},
	}
	data, err := json.Marshal(profile)
	if err != nil {
		return "", err
	}
	return string(data), nil
}
