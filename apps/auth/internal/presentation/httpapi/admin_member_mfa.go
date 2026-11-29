package httpapi

import (
	"net/http"

	"github.com/labstack/echo/v4"

	"trivita-fhir/apps/auth/internal/application"
	"trivita-fhir/apps/auth/internal/domain"
	"trivita-fhir/pkg/fhir"
)

// MemberMFARequiredBody là body của POST /admin/projects/{projectId}/members/{membershipId}/mfa-required.
type MemberMFARequiredBody struct {
	Required bool `json:"required" binding:"required" example:"true"` // giá trị cờ User.mfaRequired; thiếu hoặc không phải boolean là 400
}

// MembersMFAQueryBody là body của POST /admin/projects/{projectId}/members/mfa/query.
type MembersMFAQueryBody struct {
	IDs []string `json:"ids" binding:"required" example:"0192f3a4-7b1c-7d2e-9a10-3c5e8f1b2a50"` // id membership cần đọc; 1 đến 100 phần tử, id trùng được gộp
}

// MembersMFARequiredBody là body của POST /admin/projects/{projectId}/members/mfa-required.
type MembersMFARequiredBody struct {
	Items []application.MemberMFARequiredItem `json:"items" binding:"required"` // các mục {id, required}; 1 đến 100 phần tử, id trùng được gộp (mục sau thắng)
}

// MemberMFAResultsResponse là body của hai route theo lô.
type MemberMFAResultsResponse struct {
	Results []application.MemberMFAResult `json:"results" binding:"required"` // kết quả từng mục theo thứ tự id xuất hiện lần đầu; mục lỗi có ok=false, status, error
}

// adminGetMemberMFA godoc
//
//	@Summary		Đọc trạng thái MFA của member
//	@Description	Trả cờ User.mfaRequired (chỉ cờ của user, không gộp với setting mfaRequired của project), phạm vi của user (project hoặc server), mutable (true khi phạm vi project), enrolled và enrolledMethods, kèm userId để gom nhiều membership của một user. Chỉ admin; membership ngoài project hoặc user của project khác là 403 chung. User phạm vi server vẫn đọc được (scope=server, mutable=false).
//	@Tags			admin
//	@Security		BearerAuth
//	@Produce		application/json,application/fhir+json
//	@Param			projectId		path		string	true	"id project"
//	@Param			membershipId	path		string	true	"id membership"
//	@Success		200				{object}	application.MemberMFA
//	@Failure		401				{object}	fhir.OperationOutcome
//	@Failure		403				{object}	fhir.OperationOutcome
//	@Router			/admin/projects/{projectId}/members/{membershipId}/mfa [get]
func (h *authHandlers) adminGetMemberMFA(c echo.Context) error {
	v, err := h.svc.AdminGetMemberMFA(c.Request().Context(), authState(c), c.Param("projectId"), c.Param("membershipId"))
	if err != nil {
		return writeError(c, err)
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	return c.JSON(http.StatusOK, v)
}

// adminSetMemberMFARequired godoc
//
//	@Summary		Đặt cờ bắt buộc MFA của member
//	@Description	Đặt User.mfaRequired theo body {required: boolean}; thiếu hoặc không phải boolean là 400 (trường required). Chỉ user phạm vi project của người gọi; user phạm vi server là 409 `User is not scoped to this project` (đổi cờ sẽ ảnh hưởng mọi project). Cờ này vẫn HOẶC với setting mfaRequired của project lúc đăng nhập. Có hiệu lực ở lần đăng nhập kế tiếp. Chỉ Bearer, không giới hạn login:admin. Trả trạng thái sau khi ghi.
//	@Tags			admin
//	@Security		BearerAuth
//	@Accept			json
//	@Produce		application/json,application/fhir+json
//	@Param			projectId		path		string					true	"id project"
//	@Param			membershipId	path		string					true	"id membership"
//	@Param			body			body		MemberMFARequiredBody	true	"Giá trị cờ"
//	@Success		200				{object}	application.MemberMFA
//	@Failure		400				{object}	fhir.OperationOutcome
//	@Failure		401				{object}	fhir.OperationOutcome
//	@Failure		403				{object}	fhir.OperationOutcome
//	@Failure		409				{object}	fhir.OperationOutcome
//	@Router			/admin/projects/{projectId}/members/{membershipId}/mfa-required [post]
func (h *authHandlers) adminSetMemberMFARequired(c echo.Context) error {
	b, err := readBody(c)
	if err != nil {
		return writeError(c, err)
	}
	required, ok := b["required"].(bool)
	if !ok {
		return writeError(c, domain.BadRequestAt("required must be a boolean", "required"))
	}
	v, err := h.svc.AdminSetMemberMFARequired(c.Request().Context(), authState(c), c.Param("projectId"), c.Param("membershipId"), required)
	if err != nil {
		return writeError(c, err)
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	return c.JSON(http.StatusOK, v)
}

// adminQueryMembersMFA godoc
//
//	@Summary		Đọc trạng thái MFA của nhiều member (theo lô)
//	@Description	Body {ids: [membershipId]}, 1 đến 100 id (rỗng, quá 100 hoặc id không phải UUID là 400); id trùng được gộp. Trả results từng mục: ok=true kèm userId, mfaRequired, scope, mutable, enrolled, enrolledMethods; ok=false kèm status và error (membership ngoài project là 403) và không hủy cả lô. Chỉ Bearer, không giới hạn login:admin.
//	@Tags			admin
//	@Security		BearerAuth
//	@Accept			json
//	@Produce		application/json,application/fhir+json
//	@Param			projectId	path		string				true	"id project"
//	@Param			body		body		MembersMFAQueryBody	true	"Danh sách id membership"
//	@Success		200			{object}	MemberMFAResultsResponse
//	@Failure		400			{object}	fhir.OperationOutcome
//	@Failure		401			{object}	fhir.OperationOutcome
//	@Failure		403			{object}	fhir.OperationOutcome
//	@Router			/admin/projects/{projectId}/members/mfa/query [post]
func (h *authHandlers) adminQueryMembersMFA(c echo.Context) error {
	b, err := readBody(c)
	if err != nil {
		return writeError(c, err)
	}
	raw, ok := b["ids"].([]any)
	if !ok {
		return writeError(c, domain.BadRequestAt("ids must be an array", "ids"))
	}
	ids := make([]string, 0, len(raw))
	for _, v := range raw {
		s, ok := v.(string)
		if !ok || !domain.IsUUID(s) {
			return writeError(c, domain.BadRequestAt("ids must be UUIDs", "ids"))
		}
		ids = append(ids, s)
	}
	res, err := h.svc.AdminQueryMembersMFA(c.Request().Context(), authState(c), c.Param("projectId"), ids)
	if err != nil {
		return writeError(c, err)
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	return c.JSON(http.StatusOK, MemberMFAResultsResponse{Results: res})
}

// adminSetMembersMFARequired godoc
//
//	@Summary		Đặt cờ bắt buộc MFA cho nhiều member (theo lô)
//	@Description	Body {items: [{id, required}]}, 1 đến 100 mục (rỗng, quá 100, mục không phải object hoặc id không phải UUID là 400); id trùng được gộp (mục sau thắng). Mỗi mục đi qua cùng kiểm tra như route đơn: `required` không phải boolean là 400 của mục, user phạm vi server là 409, membership ngoài project là 403; mục lỗi có ok=false, status, error và không hủy cả lô. Chỉ Bearer, không giới hạn login:admin.
//	@Tags			admin
//	@Security		BearerAuth
//	@Accept			json
//	@Produce		application/json,application/fhir+json
//	@Param			projectId	path		string					true	"id project"
//	@Param			body		body		MembersMFARequiredBody	true	"Các mục cần đặt"
//	@Success		200			{object}	MemberMFAResultsResponse
//	@Failure		400			{object}	fhir.OperationOutcome
//	@Failure		401			{object}	fhir.OperationOutcome
//	@Failure		403			{object}	fhir.OperationOutcome
//	@Router			/admin/projects/{projectId}/members/mfa-required [post]
func (h *authHandlers) adminSetMembersMFARequired(c echo.Context) error {
	b, err := readBody(c)
	if err != nil {
		return writeError(c, err)
	}
	raw, ok := b["items"].([]any)
	if !ok {
		return writeError(c, domain.BadRequestAt("items must be an array", "items"))
	}
	items := make([]application.MemberMFARequiredItem, 0, len(raw))
	for _, v := range raw {
		m, ok := v.(map[string]any)
		id, _ := m["id"].(string)
		if !ok || !domain.IsUUID(id) {
			return writeError(c, domain.BadRequestAt("items must be objects with a UUID id", "items"))
		}
		it := application.MemberMFARequiredItem{ID: id}
		if r, ok := m["required"].(bool); ok {
			it.Required = &r
		}
		items = append(items, it)
	}
	res, err := h.svc.AdminSetMembersMFARequired(c.Request().Context(), authState(c), c.Param("projectId"), items)
	if err != nil {
		return writeError(c, err)
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	return c.JSON(http.StatusOK, MemberMFAResultsResponse{Results: res})
}

// swag phân giải fhir.OperationOutcome trong annotation qua import của tệp này.
var _ fhir.OperationOutcome
