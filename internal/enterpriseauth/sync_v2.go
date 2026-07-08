package enterpriseauth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const directoryEmployeesV2BatchSize = 1000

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
	var out []syncEmployee
	if err := forEachDirectoryEmployeeV2(ctx, src, func(employee syncEmployee) error {
		out = append(out, employee)
		return nil
	}); err != nil {
		return nil, err
	}
	return out, nil
}

func forEachDirectoryEmployeeV2(ctx context.Context, src SyncSource, fn syncEmployeeFunc) error {
	total := 0
	for offset := 0; ; offset += directoryEmployeesV2BatchSize {
		page := offset/directoryEmployeesV2BatchSize + 1
		fmt.Printf("enterpriseauth hr_sync_v2 employees page start page=%d offset=%d limit=%d\n",
			page, offset, directoryEmployeesV2BatchSize)
		count, err := forEachDirectoryEmployeeV2Batch(ctx, src, offset, fn)
		if err != nil {
			fmt.Printf("enterpriseauth hr_sync_v2 employees page error page=%d offset=%d processed=%d error=%v\n",
				page, offset, count, err)
			return err
		}
		total += count
		fmt.Printf("enterpriseauth hr_sync_v2 employees page done page=%d offset=%d count=%d total=%d\n",
			page, offset, count, total)
		if count < directoryEmployeesV2BatchSize {
			fmt.Printf("enterpriseauth hr_sync_v2 employees done total=%d\n", total)
			return nil
		}
	}
}

func forEachDirectoryEmployeeV2Batch(ctx context.Context, src SyncSource, offset int, fn syncEmployeeFunc) (int, error) {
	query := fmt.Sprintf(`SELECT
		COALESCE("username", ''), COALESCE("realname", ''), COALESCE("resid", ''), COALESCE("department", ''),
		COALESCE("duty", ''), COALESCE("email", ''), "remove_tag", COALESCE("emptype", ''), COALESCE("title", '')
		FROM ht_employee_info
		ORDER BY "username"
		LIMIT %d OFFSET %d`, directoryEmployeesV2BatchSize, offset)
	rows, err := src.QueryContext(ctx, query)
	if err != nil {
		return 0, fmt.Errorf("enterpriseauth.loadDirectoryEmployeesV2: query source employees offset %d: %w", offset, err)
	}
	count, scanErr := scanDirectoryEmployeesV2Rows(rows, fn)
	closeErr := rows.Close()
	if scanErr != nil {
		return count, scanErr
	}
	if closeErr != nil {
		return count, fmt.Errorf("enterpriseauth.loadDirectoryEmployeesV2: close source employees offset %d: %w", offset, closeErr)
	}
	return count, nil
}

func scanDirectoryEmployeesV2Rows(rows *sql.Rows, fn syncEmployeeFunc) (int, error) {
	count := 0
	for rows.Next() {
		count++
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
			return count, fmt.Errorf("enterpriseauth.loadDirectoryEmployeesV2: scan source employee: %w", err)
		}
		rec.Workcode = strings.TrimSpace(rec.Workcode)
		if rec.Workcode == "" {
			return count, errors.New("enterpriseauth.loadDirectoryEmployeesV2: source employee row has empty username")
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
			return count, fmt.Errorf("enterpriseauth.loadDirectoryEmployeesV2: build profile for workcode %q: %w", rec.Workcode, err)
		}
		if err := fn(syncEmployee{
			Workcode:       rec.Workcode,
			DisplayName:    rec.DisplayName,
			DepartmentCode: rec.DepartmentCode,
			DepartmentName: rec.DepartmentName,
			Duty:           rec.Duty,
			Email:          rec.Email,
			Status:         statusFromRemoveTag(rec.RemoveTag),
			ProfileJSON:    profileJSON,
			SkipCreate:     isRemovedFlag(rec.RemoveTag),
		}); err != nil {
			return count, err
		}
	}
	if err := rows.Err(); err != nil {
		return count, fmt.Errorf("enterpriseauth.loadDirectoryEmployeesV2: iterate source employees: %w", err)
	}
	return count, nil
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

func isRemovedFlag(flag sql.NullInt64) bool {
	return flag.Valid && flag.Int64 == 0
}
