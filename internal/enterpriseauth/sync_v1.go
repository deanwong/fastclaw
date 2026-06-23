package enterpriseauth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/users"
)

type SyncSource interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

type directoryDepartment struct {
	Code        string
	Name        string
	ParentCode  string
	ParentName  string
	Manager     string
	ManagerName string
	CoChair     string
	CoChair2    string
	VP          string
	CityName    string
	AreaName    string
	OrgType     string
	YYDepCode   string
	AreaManager string
	RemoveTag   sql.NullInt64
	EZID        sql.NullInt64
	Area        sql.NullInt64
	City        sql.NullInt64
}

type directoryEmployeeV1 struct {
	Workcode       string
	DisplayName    string
	DepartmentCode string
	DepartmentName string
	Duty           string
	Telephone      string
	FAX            string
	Email          string
	RemoveTag      sql.NullInt64
	Sequence       sql.NullInt64
	EZID           sql.NullInt64
	Mobile         string
	JobID          sql.NullInt64
	XType          string
	EmployeeType   string
	WorkCity       string
	Title          string
}

func loadDirectoryEmployeesV1(ctx context.Context, src SyncSource) ([]syncEmployee, error) {
	var out []syncEmployee
	if err := forEachDirectoryEmployeeV1(ctx, src, func(employee syncEmployee) error {
		out = append(out, employee)
		return nil
	}); err != nil {
		return nil, err
	}
	return out, nil
}

func forEachDirectoryEmployeeV1(ctx context.Context, src SyncSource, fn syncEmployeeFunc) error {
	departments, err := loadDirectoryDepartmentsV1(ctx, src)
	if err != nil {
		return err
	}
	rows, err := src.QueryContext(ctx, `SELECT
		COALESCE("USERNAME", ''), COALESCE("REALNAME", ''), COALESCE("RESID", ''), COALESCE("DEPARTMENT", ''), COALESCE("DUTY", ''), COALESCE("TELEPHONE", ''),
		COALESCE("FAX", ''), COALESCE("EMAIL", ''), "REMOVE_TAG", "SEQ", "EZID", COALESCE("MOBILE", ''), "JOBID",
		COALESCE("XTYPE", ''), COALESCE("EMPTYPE", ''), COALESCE("WORKCITY", ''), COALESCE("TITLE", '')
		FROM "EVW_INTERFACEEMP"
		ORDER BY "SEQ" DESC, "USERNAME"`)
	if err != nil {
		return fmt.Errorf("enterpriseauth.loadDirectoryEmployeesV1: query source employees: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var rec directoryEmployeeV1
		if err := rows.Scan(
			&rec.Workcode,
			&rec.DisplayName,
			&rec.DepartmentCode,
			&rec.DepartmentName,
			&rec.Duty,
			&rec.Telephone,
			&rec.FAX,
			&rec.Email,
			&rec.RemoveTag,
			&rec.Sequence,
			&rec.EZID,
			&rec.Mobile,
			&rec.JobID,
			&rec.XType,
			&rec.EmployeeType,
			&rec.WorkCity,
			&rec.Title,
		); err != nil {
			return fmt.Errorf("enterpriseauth.loadDirectoryEmployeesV1: scan source employee: %w", err)
		}
		rec.Workcode = strings.TrimSpace(rec.Workcode)
		if rec.Workcode == "" {
			return errors.New("enterpriseauth.loadDirectoryEmployeesV1: source employee row has empty USERNAME")
		}
		rec.DisplayName = strings.TrimSpace(rec.DisplayName)
		rec.DepartmentCode = strings.TrimSpace(rec.DepartmentCode)
		rec.DepartmentName = strings.TrimSpace(rec.DepartmentName)
		rec.Duty = strings.TrimSpace(rec.Duty)
		rec.Telephone = strings.TrimSpace(rec.Telephone)
		rec.FAX = strings.TrimSpace(rec.FAX)
		rec.Email = strings.TrimSpace(rec.Email)
		rec.Mobile = strings.TrimSpace(rec.Mobile)
		rec.XType = strings.TrimSpace(rec.XType)
		rec.EmployeeType = strings.TrimSpace(rec.EmployeeType)
		rec.WorkCity = strings.TrimSpace(rec.WorkCity)
		rec.Title = strings.TrimSpace(rec.Title)

		profileJSON, err := buildProfileJSONV1(rec, departments[rec.DepartmentCode])
		if err != nil {
			return fmt.Errorf("enterpriseauth.loadDirectoryEmployeesV1: build profile for workcode %q: %w", rec.Workcode, err)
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
		}); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("enterpriseauth.loadDirectoryEmployeesV1: iterate source employees: %w", err)
	}
	return nil
}

func loadDirectoryDepartmentsV1(ctx context.Context, src SyncSource) (map[string]directoryDepartment, error) {
	rows, err := src.QueryContext(ctx, `SELECT
		COALESCE("RESID_HR", ''), COALESCE("NAME", ''), COALESCE("PRESID_HR", ''), COALESCE("PNAME", ''), "REMOVE_TAG", "EZID",
		COALESCE("COCHAIR", ''), COALESCE("COCHAIR2", ''), COALESCE("VP", ''), COALESCE("CITYNAME", ''), "AREA", COALESCE("AREANAME", ''),
		COALESCE("ORGTYPE", ''), COALESCE("YYDEPCODE", ''), COALESCE("AREAMANAGER", ''), "CITY", COALESCE("MANAGER", ''), COALESCE("MAJOR", '')
		FROM "OVW_INTERFACEDEPT"`)
	if err != nil {
		return nil, fmt.Errorf("enterpriseauth.loadDirectoryDepartmentsV1: query source departments: %w", err)
	}
	defer rows.Close()

	out := make(map[string]directoryDepartment)
	for rows.Next() {
		var rec directoryDepartment
		if err := rows.Scan(
			&rec.Code,
			&rec.Name,
			&rec.ParentCode,
			&rec.ParentName,
			&rec.RemoveTag,
			&rec.EZID,
			&rec.CoChair,
			&rec.CoChair2,
			&rec.VP,
			&rec.CityName,
			&rec.Area,
			&rec.AreaName,
			&rec.OrgType,
			&rec.YYDepCode,
			&rec.AreaManager,
			&rec.City,
			&rec.Manager,
			&rec.ManagerName,
		); err != nil {
			return nil, fmt.Errorf("enterpriseauth.loadDirectoryDepartmentsV1: scan source department: %w", err)
		}
		code := strings.TrimSpace(rec.Code)
		if code == "" {
			return nil, errors.New("enterpriseauth.loadDirectoryDepartmentsV1: source department row has empty RESID_HR")
		}
		out[code] = rec
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("enterpriseauth.loadDirectoryDepartmentsV1: iterate source departments: %w", err)
	}
	return out, nil
}

func buildProfileJSONV1(employee directoryEmployeeV1, department directoryDepartment) (string, error) {
	type departmentProfile struct {
		Code        string `json:"code,omitempty"`
		Name        string `json:"name,omitempty"`
		ParentCode  string `json:"parentCode,omitempty"`
		ParentName  string `json:"parentName,omitempty"`
		Manager     string `json:"manager,omitempty"`
		ManagerName string `json:"managerName,omitempty"`
		CoChair     string `json:"coChair,omitempty"`
		CoChair2    string `json:"coChair2,omitempty"`
		VP          string `json:"vp,omitempty"`
		CityName    string `json:"cityName,omitempty"`
		AreaName    string `json:"areaName,omitempty"`
		OrgType     string `json:"orgType,omitempty"`
		YYDepCode   string `json:"yyDepCode,omitempty"`
		AreaManager string `json:"areaManager,omitempty"`
		Active      bool   `json:"active"`
		EZID        *int64 `json:"ezid,omitempty"`
		Area        *int64 `json:"area,omitempty"`
		City        *int64 `json:"city,omitempty"`
	}
	type employeeProfile struct {
		Workcode       string `json:"workcode"`
		DisplayName    string `json:"displayName,omitempty"`
		DepartmentCode string `json:"departmentCode,omitempty"`
		DepartmentName string `json:"departmentName,omitempty"`
		Duty           string `json:"duty,omitempty"`
		Title          string `json:"title,omitempty"`
		Telephone      string `json:"telephone,omitempty"`
		FAX            string `json:"fax,omitempty"`
		Email          string `json:"email,omitempty"`
		Mobile         string `json:"mobile,omitempty"`
		EmployeeType   string `json:"employeeType,omitempty"`
		XType          string `json:"xType,omitempty"`
		WorkCity       string `json:"workCity,omitempty"`
		Sequence       *int64 `json:"sequence,omitempty"`
		EZID           *int64 `json:"ezid,omitempty"`
		JobID          *int64 `json:"jobId,omitempty"`
		Active         bool   `json:"active"`
	}
	profile := struct {
		Employee   employeeProfile    `json:"employee"`
		Department *departmentProfile `json:"department,omitempty"`
	}{
		Employee: employeeProfile{
			Workcode:       employee.Workcode,
			DisplayName:    employee.DisplayName,
			DepartmentCode: employee.DepartmentCode,
			DepartmentName: employee.DepartmentName,
			Duty:           employee.Duty,
			Title:          employee.Title,
			Telephone:      employee.Telephone,
			FAX:            employee.FAX,
			Email:          employee.Email,
			Mobile:         employee.Mobile,
			EmployeeType:   employee.EmployeeType,
			XType:          employee.XType,
			WorkCity:       employee.WorkCity,
			Sequence:       nullInt64Ptr(employee.Sequence),
			EZID:           nullInt64Ptr(employee.EZID),
			JobID:          nullInt64Ptr(employee.JobID),
			Active:         isActiveFlag(employee.RemoveTag),
		},
	}
	if department.Code != "" {
		profile.Department = &departmentProfile{
			Code:        department.Code,
			Name:        department.Name,
			ParentCode:  department.ParentCode,
			ParentName:  department.ParentName,
			Manager:     department.Manager,
			ManagerName: department.ManagerName,
			CoChair:     department.CoChair,
			CoChair2:    department.CoChair2,
			VP:          department.VP,
			CityName:    department.CityName,
			AreaName:    department.AreaName,
			OrgType:     department.OrgType,
			YYDepCode:   department.YYDepCode,
			AreaManager: department.AreaManager,
			Active:      isActiveFlag(department.RemoveTag),
			EZID:        nullInt64Ptr(department.EZID),
			Area:        nullInt64Ptr(department.Area),
			City:        nullInt64Ptr(department.City),
		}
	}
	data, err := json.Marshal(profile)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func isActiveFlag(flag sql.NullInt64) bool {
	return flag.Valid && flag.Int64 == 1
}

func statusFromRemoveTag(flag sql.NullInt64) string {
	if isActiveFlag(flag) {
		return users.StatusActive
	}
	return users.StatusDisabled
}

func nullInt64Ptr(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	n := v.Int64
	return &n
}
