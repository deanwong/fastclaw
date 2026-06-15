package enterpriseauth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
)

type SyncService struct {
	store    store.Store
	accounts *users.Accounts
}

type SyncInput struct {
	Workcode     string
	Username     string
	Email        string
	DisplayName  string
	Status       string
	ProfileJSON  string
	LastSyncedAt time.Time
}

type DirectorySyncSummary struct {
	Total    int
	Created  int
	Updated  int
	Disabled int
	Skipped  int
	Failed   int
	Errors   []DirectorySyncRowError
}

type DirectorySyncOptions struct {
	ContinueOnRowError bool
}

type DirectorySyncRowError struct {
	Row      int
	Workcode string
	Err      error
}

func (e DirectorySyncRowError) Error() string {
	if e.Err == nil {
		return fmt.Sprintf("row %d workcode %q", e.Row, e.Workcode)
	}
	return fmt.Sprintf("row %d workcode %q: %v", e.Row, e.Workcode, e.Err)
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

type directoryEmployee struct {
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

type employeeRowIter struct {
	rows *sql.Rows
}

func NewSyncService(st store.Store) (*SyncService, error) {
	if st == nil {
		return nil, errors.New("enterpriseauth.NewSyncService: store is required")
	}
	accounts, err := users.NewAccounts(st)
	if err != nil {
		return nil, err
	}
	return &SyncService{store: st, accounts: accounts}, nil
}

// SyncFromSource applies one full upstream snapshot onto local gateway-managed
// users. The source tables are full-refresh, but local application is
// incremental:
//   - if (provider="corp_gateway", external_id=workcode) is missing locally,
//     create a new user + mapping
//   - if the mapping already exists, update the existing local user in place
//   - if source remove_tag=0, mark that local user disabled
//
// It deliberately does NOT disable or delete users simply because they are
// absent from today's snapshot. Upstream data is soft-delete only, so local
// disablement follows remove_tag rather than set-difference against the
// previous sync.
func (s *SyncService) SyncFromSource(ctx context.Context, src *sql.DB, syncedAt time.Time) (DirectorySyncSummary, error) {
	return s.SyncFromSourceWithOptions(ctx, src, syncedAt, DirectorySyncOptions{})
}

func (s *SyncService) SyncFromSourceWithOptions(ctx context.Context, src *sql.DB, syncedAt time.Time, opts DirectorySyncOptions) (DirectorySyncSummary, error) {
	if src == nil {
		return DirectorySyncSummary{}, errors.New("enterpriseauth.SyncService.SyncFromSource: source db is required")
	}
	if syncedAt.IsZero() {
		syncedAt = time.Now().UTC()
	}
	departments, err := loadDirectoryDepartments(ctx, src)
	if err != nil {
		return DirectorySyncSummary{}, err
	}
	employees, err := openDirectoryEmployees(ctx, src)
	if err != nil {
		return DirectorySyncSummary{}, err
	}
	defer employees.Close()
	var summary DirectorySyncSummary
	for idx := 0; ; idx++ {
		employee, ok, err := employees.Next()
		if err != nil {
			return summary, err
		}
		if !ok {
			break
		}
		summary.Total++
		existing, err := s.store.GetExternalIdentity(ctx, ProviderCorpGateway, strings.TrimSpace(employee.Workcode))
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return summary, fmt.Errorf("enterpriseauth.SyncService.SyncFromSource: check existing identity for row %d: %w", idx+1, err)
		}
		profileJSON, err := buildProfileJSON(employee, departments[employee.DepartmentCode])
		if err != nil {
			return summary, fmt.Errorf("enterpriseauth.SyncService.SyncFromSource: build profile for workcode %q: %w", employee.Workcode, err)
		}
		status := users.StatusDisabled
		if isActiveFlag(employee.RemoveTag) {
			status = users.StatusActive
		}
		if _, err := s.UpsertUser(ctx, SyncInput{
			Workcode:     employee.Workcode,
			Username:     employee.Workcode,
			Email:        employee.Email,
			DisplayName:  employee.DisplayName,
			Status:       status,
			ProfileJSON:  profileJSON,
			LastSyncedAt: syncedAt,
		}); err != nil {
			if opts.ContinueOnRowError {
				summary.Skipped++
				summary.Failed++
				summary.Errors = append(summary.Errors, DirectorySyncRowError{
					Row:      idx + 1,
					Workcode: employee.Workcode,
					Err:      err,
				})
				continue
			}
			return summary, fmt.Errorf("enterpriseauth.SyncService.SyncFromSource: sync workcode %q: %w", employee.Workcode, err)
		}
		if existing == nil {
			summary.Created++
		} else {
			summary.Updated++
		}
		if status == users.StatusDisabled {
			summary.Disabled++
		}
	}
	return summary, nil
}

func (s *SyncService) UpsertUser(ctx context.Context, in SyncInput) (*users.Account, error) {
	workcode := strings.TrimSpace(in.Workcode)
	if workcode == "" {
		return nil, errors.New("enterpriseauth.SyncService.UpsertUser: workcode is required")
	}
	username, email := normalizeSyncIdentity(workcode, in.Username, in.Email)
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = users.StatusActive
	}
	if status != users.StatusActive && status != users.StatusDisabled {
		return nil, errors.New("enterpriseauth.SyncService.UpsertUser: invalid status")
	}
	existing, err := s.store.GetExternalIdentity(ctx, ProviderCorpGateway, workcode)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if existing != nil {
		userRecord, err := s.store.GetUser(ctx, existing.UserID)
		if err != nil {
			return nil, err
		}
		userRecord.Username = username
		userRecord.Email = email
		userRecord.DisplayName = strings.TrimSpace(in.DisplayName)
		userRecord.Status = status
		userRecord.AuthSource = users.AuthSourceCorpGateway
		if err := s.store.UpdateUser(ctx, userRecord); err != nil {
			return nil, err
		}
		existing.Status = status
		existing.ProfileJSON = in.ProfileJSON
		existing.LastSyncedAt = in.LastSyncedAt
		if err := s.store.UpsertExternalIdentity(ctx, existing); err != nil {
			return nil, err
		}
		return s.accounts.Get(ctx, userRecord.ID)
	}
	acct, err := s.accounts.Create(ctx, users.CreateInput{
		Username:    username,
		Email:       email,
		DisplayName: strings.TrimSpace(in.DisplayName),
		Role:        users.RoleUser,
		AuthSource:  users.AuthSourceCorpGateway,
	})
	if err != nil {
		return nil, err
	}
	if status == users.StatusDisabled {
		if _, err := s.accounts.Update(ctx, acct.ID, "", "", status, nil); err != nil {
			return nil, err
		}
		acct, err = s.accounts.Get(ctx, acct.ID)
		if err != nil {
			return nil, err
		}
	}
	if err := s.store.UpsertExternalIdentity(ctx, &store.ExternalIdentityRecord{
		Provider:     ProviderCorpGateway,
		ExternalID:   workcode,
		UserID:       acct.ID,
		Status:       status,
		ProfileJSON:  in.ProfileJSON,
		LastSyncedAt: in.LastSyncedAt,
	}); err != nil {
		return nil, err
	}
	return acct, nil
}

func loadDirectoryDepartments(ctx context.Context, src *sql.DB) (map[string]directoryDepartment, error) {
	rows, err := src.QueryContext(ctx, `SELECT
		COALESCE("RESID_HR", ''), COALESCE("NAME", ''), COALESCE("PRESID_HR", ''), COALESCE("PNAME", ''), "REMOVE_TAG", "EZID",
		COALESCE("COCHAIR", ''), COALESCE("COCHAIR2", ''), COALESCE("VP", ''), COALESCE("CITYNAME", ''), "AREA", COALESCE("AREANAME", ''),
		COALESCE("ORGTYPE", ''), COALESCE("YYDEPCODE", ''), COALESCE("AREAMANAGER", ''), "CITY", COALESCE("MANAGER", ''), COALESCE("MAJOR", '')
		FROM "OVW_INTERFACEDEPT"`)
	if err != nil {
		return nil, fmt.Errorf("enterpriseauth.loadDirectoryDepartments: query source departments: %w", err)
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
			return nil, fmt.Errorf("enterpriseauth.loadDirectoryDepartments: scan source department: %w", err)
		}
		code := strings.TrimSpace(rec.Code)
		if code == "" {
			return nil, errors.New("enterpriseauth.loadDirectoryDepartments: source department row has empty RESID_HR")
		}
		out[code] = rec
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("enterpriseauth.loadDirectoryDepartments: iterate source departments: %w", err)
	}
	return out, nil
}

func openDirectoryEmployees(ctx context.Context, src *sql.DB) (*employeeRowIter, error) {
	rows, err := src.QueryContext(ctx, `SELECT
		COALESCE("USERNAME", ''), COALESCE("REALNAME", ''), COALESCE("RESID", ''), COALESCE("DEPARTMENT", ''), COALESCE("DUTY", ''), COALESCE("TELEPHONE", ''),
		COALESCE("FAX", ''), COALESCE("EMAIL", ''), "REMOVE_TAG", "SEQ", "EZID", COALESCE("MOBILE", ''), "JOBID",
		COALESCE("XTYPE", ''), COALESCE("EMPTYPE", ''), COALESCE("WORKCITY", ''), COALESCE("TITLE", '')
		FROM "EVW_INTERFACEEMP"
		ORDER BY "SEQ" DESC, "USERNAME"`)
	if err != nil {
		return nil, fmt.Errorf("enterpriseauth.openDirectoryEmployees: query source employees: %w", err)
	}
	return &employeeRowIter{rows: rows}, nil
}

func (it *employeeRowIter) Next() (directoryEmployee, bool, error) {
	if it == nil || it.rows == nil {
		return directoryEmployee{}, false, nil
	}
	if !it.rows.Next() {
		if err := it.rows.Err(); err != nil {
			return directoryEmployee{}, false, fmt.Errorf("enterpriseauth.employeeRowIter.Next: iterate source employees: %w", err)
		}
		return directoryEmployee{}, false, nil
	}
	var rec directoryEmployee
	if err := it.rows.Scan(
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
		return directoryEmployee{}, false, fmt.Errorf("enterpriseauth.employeeRowIter.Next: scan source employee: %w", err)
	}
	rec.Workcode = strings.TrimSpace(rec.Workcode)
	if rec.Workcode == "" {
		return directoryEmployee{}, false, errors.New("enterpriseauth.employeeRowIter.Next: source employee row has empty USERNAME")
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
	return rec, true, nil
}

func (it *employeeRowIter) Close() error {
	if it == nil || it.rows == nil {
		return nil
	}
	return it.rows.Close()
}

func buildProfileJSON(employee directoryEmployee, department directoryDepartment) (string, error) {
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

func normalizeSyncIdentity(workcode, username, email string) (string, string) {
	username = strings.TrimSpace(username)
	if username == "" {
		username = workcode
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		email = strings.ToLower(strings.TrimSpace(workcode)) + "@corp-gateway.local"
	}
	return username, email
}

func isActiveFlag(flag sql.NullInt64) bool {
	return flag.Valid && flag.Int64 == 1
}

func nullInt64Ptr(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	n := v.Int64
	return &n
}
