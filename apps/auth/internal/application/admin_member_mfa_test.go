package application_test

import (
	"context"
	"strconv"
	"testing"

	"trivita-fhir/apps/auth/internal/application"
	"trivita-fhir/apps/auth/internal/domain"
	"trivita-fhir/pkg/fhir"
)

func (f *admFix) nonAdmin() *application.AuthState {
	plain := *f.caller
	pm := *f.am
	pm.Admin = nil
	plain.Membership = &pm
	return &plain
}

func TestAdminMemberMFAGetAndSet(t *testing.T) {
	eachEnv(t, func(t *testing.T, e *env) {
		f := e.adminFixture()
		ctx := context.Background()
		u, mm := f.member("a@adm.example.org", false, func(u *fhir.User, _ *fhir.ProjectMembership) {})
		got, err := f.svc.AdminGetMemberMFA(ctx, f.caller, f.project.ID, mm.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.UserID != u.ID || got.MfaRequired || got.Scope != "project" || !got.Mutable || got.Enrolled || got.EnrolledMethods == nil || len(got.EnrolledMethods) != 0 {
			t.Fatalf("get ban đầu: %+v", got)
		}
		// bật: cờ user ghi, kết quả trả trạng thái mới, domain.IsMFARequired thấy ngay
		if got, err = f.svc.AdminSetMemberMFARequired(ctx, f.caller, f.project.ID, mm.ID, true); err != nil || !got.MfaRequired || got.UserID != u.ID {
			t.Fatalf("bật: %+v %v", got, err)
		}
		if !domain.IsTrue(e.getUser(u.ID).MfaRequired) || !domain.IsMFARequired(e.getUser(u.ID), f.project) {
			t.Error("cờ bật không có hiệu lực qua domain.IsMFARequired")
		}
		// GET chỉ trả cờ user, không gộp với setting của project
		if _, err := f.svc.AdminSetMemberMFARequired(ctx, f.caller, f.project.ID, mm.ID, false); err != nil {
			t.Fatal(err)
		}
		pr := *f.project
		pr.Setting = append(append([]fhir.ProjectSetting{}, pr.Setting...), fhir.ProjectSetting{Name: "mfaRequired", ValueBoolean: ptr(true)})
		if cur := e.getUser(u.ID); domain.IsTrue(cur.MfaRequired) || !domain.IsMFARequired(cur, &pr) {
			t.Fatalf("tắt cờ user: cờ=%v, project bắt buộc thì vẫn bắt buộc", cur.MfaRequired)
		}
		if got, err = f.svc.AdminGetMemberMFA(ctx, f.caller, f.project.ID, mm.ID); err != nil || got.MfaRequired {
			t.Fatalf("get sau tắt: %+v %v", got, err)
		}
		// đã đăng ký: enrolled/methods
		if _, err := e.svc.Users.Mutate(ctx, u.ID, func(x *fhir.User) error {
			x.MfaEnrolled, x.MfaMethod = ptr(true), []string{"totp", "email"}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if got, _ = f.svc.AdminGetMemberMFA(ctx, f.caller, f.project.ID, mm.ID); !got.Enrolled || len(got.EnrolledMethods) != 2 {
			t.Errorf("enrolled: %+v", got)
		}
	})
}

func TestAdminMemberMFAScopeAndForbidden(t *testing.T) {
	eachEnv(t, func(t *testing.T, e *env) {
		f := e.adminFixture()
		ctx := context.Background()
		// user phạm vi server: đọc được (mutable=false), ghi là 409, không đổi gì
		su := e.user("srv@adm.example.org", nil)
		smm := e.membership(su, f.project, nil)
		got, err := f.svc.AdminGetMemberMFA(ctx, f.caller, f.project.ID, smm.ID)
		if err != nil || got.Scope != "server" || got.Mutable || got.UserID != su.ID {
			t.Fatalf("get server-scope: %+v %v", got, err)
		}
		_, err = f.svc.AdminSetMemberMFARequired(ctx, f.caller, f.project.ID, smm.ID, true)
		wantErr(t, err, domain.KindConflict, "User is not scoped to this project")
		if domain.IsTrue(e.getUser(su.ID).MfaRequired) {
			t.Error("user server-scope bị đổi cờ")
		}
		// membership ngoài project: 403 chung
		other := e.project(nil)
		ou := e.user("o@other.example.org", func(u *fhir.User) { u.Project = &fhir.Reference{Reference: "Project/" + other.ID} })
		omm := e.membership(ou, other, nil)
		_, err = f.svc.AdminGetMemberMFA(ctx, f.caller, f.project.ID, omm.ID)
		wantErr(t, err, domain.KindForbidden, "")
		_, err = f.svc.AdminSetMemberMFARequired(ctx, f.caller, f.project.ID, omm.ID, true)
		wantErr(t, err, domain.KindForbidden, "")
		_, err = f.svc.AdminGetMemberMFA(ctx, f.caller, f.project.ID, "khong-co")
		wantErr(t, err, domain.KindForbidden, "")
		// membership của project mình nhưng user thuộc project KHÁC: 403
		xu := e.user("x@other.example.org", func(u *fhir.User) { u.Project = &fhir.Reference{Reference: "Project/" + other.ID} })
		xmm := e.membership(xu, f.project, nil)
		_, err = f.svc.AdminGetMemberMFA(ctx, f.caller, f.project.ID, xmm.ID)
		wantErr(t, err, domain.KindForbidden, "")
		_, err = f.svc.AdminSetMemberMFARequired(ctx, f.caller, f.project.ID, xmm.ID, true)
		wantErr(t, err, domain.KindForbidden, "")
		if domain.IsTrue(e.getUser(xu.ID).MfaRequired) {
			t.Error("user project khác bị đổi cờ")
		}
		// không phải admin / projectId lệch
		_, mm := f.member("b@adm.example.org", false, nil)
		_, err = f.svc.AdminGetMemberMFA(ctx, f.nonAdmin(), f.project.ID, mm.ID)
		wantErr(t, err, domain.KindForbidden, "")
		_, err = f.svc.AdminSetMemberMFARequired(ctx, f.nonAdmin(), f.project.ID, mm.ID, true)
		wantErr(t, err, domain.KindForbidden, "")
		_, err = f.svc.AdminSetMemberMFARequired(ctx, f.caller, "khac", mm.ID, true)
		wantErr(t, err, domain.KindForbidden, "")
		_, err = f.svc.AdminQueryMembersMFA(ctx, f.nonAdmin(), f.project.ID, []string{mm.ID})
		wantErr(t, err, domain.KindForbidden, "")
		_, err = f.svc.AdminSetMembersMFARequired(ctx, f.nonAdmin(), f.project.ID, []application.MemberMFARequiredItem{{ID: mm.ID, Required: ptr(true)}})
		wantErr(t, err, domain.KindForbidden, "")
		if domain.IsTrue(e.getUser(mm.User.Reference[len("User/"):]).MfaRequired) {
			t.Error("người gọi không phải admin vẫn đổi được cờ")
		}
	})
}

func TestAdminMemberMFABatchPartialFailureAndDuplicates(t *testing.T) {
	eachEnv(t, func(t *testing.T, e *env) {
		f := e.adminFixture()
		ctx := context.Background()
		u1, m1 := f.member("c1@adm.example.org", false, nil)
		u2, m2 := f.member("c2@adm.example.org", false, nil)
		su := e.user("srv@adm.example.org", nil)
		sm := e.membership(su, f.project, nil)
		items := []application.MemberMFARequiredItem{
			{ID: m1.ID, Required: ptr(false)},
			{ID: sm.ID, Required: ptr(true)},      // 409
			{ID: "khong-co", Required: ptr(true)}, // 403
			{ID: m2.ID},                           // thiếu required: 400
			{ID: m1.ID, Required: ptr(true)},      // trùng: mục sau thắng
		}
		res, err := f.svc.AdminSetMembersMFARequired(ctx, f.caller, f.project.ID, items)
		if err != nil {
			t.Fatal(err)
		}
		if len(res) != 4 {
			t.Fatalf("id trùng phải được gộp: %+v", res)
		}
		if r := res[0]; r.ID != m1.ID || !r.OK || r.MfaRequired == nil || !*r.MfaRequired || r.UserID != u1.ID || r.Scope != "project" {
			t.Errorf("mục 1: %+v", r)
		}
		for i, want := range []struct {
			status int
			msg    string
		}{{409, "User is not scoped to this project"}, {403, ""}, {400, "required must be a boolean"}} {
			r := res[i+1]
			if r.OK || r.Status != want.status || (want.msg != "" && r.Error != want.msg) || r.Error == "" {
				t.Errorf("mục %d: %+v", i+2, r)
			}
		}
		if !domain.IsTrue(e.getUser(u1.ID).MfaRequired) || domain.IsTrue(e.getUser(u2.ID).MfaRequired) || domain.IsTrue(e.getUser(su.ID).MfaRequired) {
			t.Error("mục lỗi làm hỏng lô hoặc ghi nhầm")
		}
		q, err := f.svc.AdminQueryMembersMFA(ctx, f.caller, f.project.ID, []string{m1.ID, sm.ID, "khong-co", m1.ID})
		if err != nil || len(q) != 3 {
			t.Fatalf("query: %+v %v", q, err)
		}
		if !q[0].OK || !*q[0].MfaRequired || q[0].UserID != u1.ID || !q[1].OK || q[1].Scope != "server" || *q[1].Mutable || q[2].OK || q[2].Status != 403 {
			t.Errorf("query: %+v", q)
		}
	})
}

func TestAdminMemberMFABatchLimits(t *testing.T) {
	eachEnv(t, func(t *testing.T, e *env) {
		f := e.adminFixture()
		ctx := context.Background()
		_, err := f.svc.AdminQueryMembersMFA(ctx, f.caller, f.project.ID, nil)
		wantErr(t, err, domain.KindBadRequest, "At least one item is required")
		_, err = f.svc.AdminSetMembersMFARequired(ctx, f.caller, f.project.ID, nil)
		wantErr(t, err, domain.KindBadRequest, "At least one item is required")
		ids := make([]string, 101)
		items := make([]application.MemberMFARequiredItem, 101)
		for i := range ids {
			ids[i] = "id-" + strconv.Itoa(i)
			items[i] = application.MemberMFARequiredItem{ID: ids[i], Required: ptr(true)}
		}
		_, err = f.svc.AdminQueryMembersMFA(ctx, f.caller, f.project.ID, ids)
		wantErr(t, err, domain.KindBadRequest, "Too many items (maximum 100)")
		_, err = f.svc.AdminSetMembersMFARequired(ctx, f.caller, f.project.ID, items)
		wantErr(t, err, domain.KindBadRequest, "Too many items (maximum 100)")
		// đúng 100 mục (đều lỗi 403 vì id lạ) vẫn được xử lý từng mục
		res, err := f.svc.AdminQueryMembersMFA(ctx, f.caller, f.project.ID, ids[:100])
		if err != nil || len(res) != 100 || res[99].OK {
			t.Errorf("100 mục: %d %v", len(res), err)
		}
	})
}
