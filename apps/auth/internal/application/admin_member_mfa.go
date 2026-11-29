package application

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"trivita-fhir/apps/auth/internal/domain"
	"trivita-fhir/pkg/fhir"
)

// maxMemberMFABatch là số mục tối đa của một lần gọi theo lô (đọc hoặc ghi cờ MFA).
const maxMemberMFABatch = 100

// Phạm vi của User đối với project của người gọi.
const (
	MemberScopeProject = "project" // User.project là project của người gọi: admin đổi được cờ
	MemberScopeServer  = "server"  // User không thuộc project nào (dùng chung nhiều project): chỉ đọc
)

// MemberMFA là trạng thái MFA của user thuộc một membership. MfaRequired là cờ của riêng User (không gộp với setting mfaRequired của project).
type MemberMFA struct {
	UserID          string   `json:"userId" binding:"required" example:"0192f3a4-7b1c-7d2e-9a10-3c5e8f1b2a40"` // id User của membership; nhiều membership của một user dùng chung cờ này
	MfaRequired     bool     `json:"mfaRequired" binding:"required" example:"true"`                            // cờ User.mfaRequired (chỉ cờ của user, không gộp với setting của project)
	Scope           string   `json:"scope" binding:"required" enums:"project,server" example:"project"`        // phạm vi của user so với project của người gọi
	Mutable         bool     `json:"mutable" binding:"required" example:"true"`                                // true khi scope=project: admin đặt được cờ; false (server) thì POST mfa-required là 409
	Enrolled        bool     `json:"enrolled" binding:"required" example:"false"`                              // user đã đăng ký ít nhất một yếu tố MFA
	EnrolledMethods []string `json:"enrolledMethods" binding:"required" enums:"totp,email" example:"totp"`     // các yếu tố MFA đã đăng ký (mảng rỗng nếu chưa có)
}

// MemberMFAResult là kết quả của MỘT mục trong lô. ok=true thì các trường trạng thái có mặt; ok=false thì có status và error (mục lỗi không hủy cả lô).
type MemberMFAResult struct {
	ID              string   `json:"id" binding:"required" example:"0192f3a4-7b1c-7d2e-9a10-3c5e8f1b2a50"` // id membership của mục
	OK              bool     `json:"ok" binding:"required" example:"true"`                                 // mục được xử lý thành công
	Status          int      `json:"status,omitempty" example:"409"`                                       // mã HTTP tương ứng khi ok=false
	Error           string   `json:"error,omitempty" example:"User is not scoped to this project"`         // thông điệp lỗi khi ok=false
	UserID          string   `json:"userId,omitempty" example:"0192f3a4-7b1c-7d2e-9a10-3c5e8f1b2a40"`      // id User (khi ok=true)
	MfaRequired     *bool    `json:"mfaRequired,omitempty" example:"true"`                                 // cờ User.mfaRequired sau thao tác (khi ok=true)
	Scope           string   `json:"scope,omitempty" enums:"project,server" example:"project"`             // phạm vi của user (khi ok=true)
	Mutable         *bool    `json:"mutable,omitempty" example:"true"`                                     // scope==project (khi ok=true)
	Enrolled        *bool    `json:"enrolled,omitempty" example:"false"`                                   // đã đăng ký yếu tố MFA (khi ok=true)
	EnrolledMethods []string `json:"enrolledMethods,omitempty" enums:"totp,email" example:"totp"`          // yếu tố MFA đã đăng ký (khi ok=true)
}

// MemberMFARequiredItem là một mục của lô đặt cờ.
type MemberMFARequiredItem struct {
	ID       string `json:"id" binding:"required" example:"0192f3a4-7b1c-7d2e-9a10-3c5e8f1b2a50"` // id membership
	Required *bool  `json:"required" binding:"required" example:"true"`                           // giá trị cờ User.mfaRequired cần đặt; thiếu hoặc không phải boolean là 400 cho mục đó
}

// adminMemberUserScoped giống adminMemberUser nhưng user ở phạm vi server không bị 403 mà được trả kèm scope="server". Membership ngoài project, user không có
// hoặc user của project khác vẫn là 403 chung.
func (s *Service) adminMemberUserScoped(ctx context.Context, a *AuthState, projectID, id string) (*fhir.ProjectMembership, *fhir.User, string, error) {
	m, err := s.adminMember(ctx, a, projectID, id)
	if err != nil {
		return nil, nil, "", err
	}
	ref := refOf(m.User)
	if !strings.HasPrefix(ref, "User/") {
		return nil, nil, "", errAdminForbidden
	}
	u, err := s.Users.Get(ctx, idOf(ref))
	if err != nil {
		if domain.KindOf(err) == domain.KindNotFound {
			return nil, nil, "", errAdminForbidden
		}
		return nil, nil, "", err
	}
	switch refOf(u.Project) {
	case "Project/" + a.Project.ID:
		return m, u, MemberScopeProject, nil
	case "":
		return m, u, MemberScopeServer, nil
	}
	return nil, nil, "", errAdminForbidden
}

func memberMFAOf(u *fhir.User, scope string) *MemberMFA {
	methods := domain.EnrolledMFAMethods(u)
	if methods == nil {
		methods = []string{}
	}
	return &MemberMFA{UserID: u.ID, MfaRequired: domain.IsTrue(u.MfaRequired), Scope: scope, Mutable: scope == MemberScopeProject, Enrolled: len(methods) > 0, EnrolledMethods: methods}
}

// AdminGetMemberMFA đọc trạng thái MFA của user thuộc membership (GET .../members/:mid/mfa). Chỉ admin của project; membership ngoài project hoặc user của project khác là 403 chung.
// User phạm vi server vẫn đọc được (scope="server", mutable=false).
func (s *Service) AdminGetMemberMFA(ctx context.Context, a *AuthState, projectID, id string) (*MemberMFA, error) {
	_, u, scope, err := s.adminMemberUserScoped(ctx, a, projectID, id)
	if err != nil {
		return nil, err
	}
	return memberMFAOf(u, scope), nil
}

// AdminSetMemberMFARequired đặt User.mfaRequired của user thuộc membership (POST .../members/:mid/mfa-required). User phạm vi server là 409 (đổi cờ sẽ ảnh hưởng mọi project).
// Không đổi domain.IsMFARequired: cờ này vẫn HOẶC với setting của project lúc đăng nhập. Trả trạng thái sau khi ghi.
func (s *Service) AdminSetMemberMFARequired(ctx context.Context, a *AuthState, projectID, id string, required bool) (*MemberMFA, error) {
	if err := s.requireMFA(); err != nil {
		return nil, err
	}
	m, u, scope, err := s.adminMemberUserScoped(ctx, a, projectID, id)
	if err != nil {
		return nil, err
	}
	if scope != MemberScopeProject {
		return nil, domain.Conflict("User is not scoped to this project")
	}
	nu, err := s.Users.Mutate(ctx, u.ID, func(x *fhir.User) error {
		x.MfaRequired = ptrBool(required)
		return nil
	})
	if err != nil {
		if errors.Is(err, domain.ErrVersionConflict) {
			return nil, domain.Conflict("Resource was modified concurrently, retry")
		}
		return nil, err
	}
	s.Logger.WarnContext(ctx, "đặt cờ bắt buộc MFA của user", "audit", true, "actor", refOf(a.Membership.User), "project_id", a.Project.ID, "membership_id", m.ID, "user_id", u.ID, "required", required)
	return memberMFAOf(nu, scope), nil
}

// batchItemError chuyển lỗi của một mục thành kết quả; lỗi nội bộ không lộ chi tiết.
func batchItemError(id string, err error) MemberMFAResult {
	var de *domain.Error
	if errors.As(err, &de) && de.Kind != domain.KindInternal {
		return MemberMFAResult{ID: id, Status: batchStatus(de.Kind), Error: de.Message}
	}
	return MemberMFAResult{ID: id, Status: http.StatusInternalServerError, Error: "Internal server error"}
}

func batchStatus(k domain.Kind) int {
	switch k {
	case domain.KindBadRequest:
		return http.StatusBadRequest
	case domain.KindUnauthorized:
		return http.StatusUnauthorized
	case domain.KindForbidden:
		return http.StatusForbidden
	case domain.KindNotFound:
		return http.StatusNotFound
	case domain.KindConflict:
		return http.StatusConflict
	case domain.KindTooManyRequests:
		return http.StatusTooManyRequests
	case domain.KindBadGateway:
		return http.StatusBadGateway
	}
	return http.StatusInternalServerError
}

func okResult(id string, v *MemberMFA) MemberMFAResult {
	return MemberMFAResult{ID: id, OK: true, UserID: v.UserID, MfaRequired: &v.MfaRequired, Scope: v.Scope, Mutable: &v.Mutable, Enrolled: &v.Enrolled, EnrolledMethods: v.EnrolledMethods}
}

// checkBatchAdmin áp quyền admin và giới hạn kích thước lô trước khi xử lý từng mục.
func checkBatchAdmin(a *AuthState, projectID string, n int) error {
	if _, err := adminProject(a, projectID); err != nil {
		return err
	}
	if n == 0 {
		return domain.BadRequestAt("At least one item is required", "items")
	}
	if n > maxMemberMFABatch {
		return domain.BadRequestAt("Too many items (maximum 100)", "items")
	}
	return nil
}

// AdminQueryMembersMFA đọc trạng thái MFA của nhiều membership (POST .../members/mfa/query), tối đa 100 id (rỗng hoặc quá 100 là 400). Id trùng được gộp (giữ thứ tự lần đầu).
// Mỗi mục đi qua cùng kiểm tra như AdminGetMemberMFA; mục lỗi có ok=false, status, error và không hủy cả lô.
func (s *Service) AdminQueryMembersMFA(ctx context.Context, a *AuthState, projectID string, ids []string) ([]MemberMFAResult, error) {
	if err := checkBatchAdmin(a, projectID, len(ids)); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := make([]MemberMFAResult, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		v, err := s.AdminGetMemberMFA(ctx, a, projectID, id)
		if err != nil {
			out = append(out, batchItemError(id, err))
			continue
		}
		out = append(out, okResult(id, v))
	}
	return out, nil
}

// AdminSetMembersMFARequired đặt cờ cho nhiều membership (POST .../members/mfa-required), tối đa 100 mục (rỗng hoặc quá 100 là 400). Id trùng được gộp (mục SAU cùng id thắng, vị trí
// theo lần đầu). Mỗi mục đi qua cùng kiểm tra như AdminSetMemberMFARequired (`required` thiếu/không phải boolean là 400 của mục); mục lỗi không hủy cả lô. Thiếu cấu hình MFA là lỗi cả lô.
func (s *Service) AdminSetMembersMFARequired(ctx context.Context, a *AuthState, projectID string, items []MemberMFARequiredItem) ([]MemberMFAResult, error) {
	if err := checkBatchAdmin(a, projectID, len(items)); err != nil {
		return nil, err
	}
	if err := s.requireMFA(); err != nil {
		return nil, err
	}
	var order []string
	last := map[string]MemberMFARequiredItem{}
	for _, it := range items {
		if _, ok := last[it.ID]; !ok {
			order = append(order, it.ID)
		}
		last[it.ID] = it
	}
	out := make([]MemberMFAResult, 0, len(order))
	var ok, failed int
	for _, id := range order {
		it := last[id]
		if it.Required == nil {
			out = append(out, batchItemError(id, domain.BadRequestAt("required must be a boolean", "required")))
			failed++
			continue
		}
		v, err := s.AdminSetMemberMFARequired(ctx, a, projectID, id, *it.Required)
		if err != nil {
			out = append(out, batchItemError(id, err))
			failed++
			continue
		}
		out = append(out, okResult(id, v))
		ok++
	}
	s.Logger.WarnContext(ctx, "đặt cờ bắt buộc MFA theo lô", "audit", true, "actor", refOf(a.Membership.User), "project_id", a.Project.ID, "items", len(order), "ok", ok, "failed", failed)
	return out, nil
}
