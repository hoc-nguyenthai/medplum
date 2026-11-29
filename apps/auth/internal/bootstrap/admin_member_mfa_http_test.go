package bootstrap

import (
	"strings"
	"testing"
)

func TestHTTPAdminMemberMFA(t *testing.T) {
	a, hdr := newAdminAPI(t)
	pid := a.seed.Project.ID
	base := "/admin/projects/" + pid
	inv := a.do("POST", base+"/invite", `{"resourceType":"Practitioner","firstName":"Lan","lastName":"Tran","email":"lan@mfa.example.org","password":"mat-khau-moi-12345","sendEmail":false,"scope":"project"}`, hdr)
	if inv.status != 200 {
		t.Fatalf("mời: %d %s", inv.status, inv.body)
	}
	mid := inv.json()["id"].(string)
	srv := a.seed.Membership.ID // admin seed là user phạm vi server

	// GET: user project
	r := a.do("GET", base+"/members/"+mid+"/mfa", "", hdr)
	if r.status != 200 || r.hdr.Get("Cache-Control") != "no-store" || r.json()["scope"] != "project" || r.json()["mutable"] != true ||
		r.json()["mfaRequired"] != false || r.json()["userId"] == "" || r.json()["enrolled"] != false {
		t.Fatalf("get: %d %v %s", r.status, r.hdr, r.body)
	}
	uid := r.json()["userId"]
	if _, ok := r.json()["enrolledMethods"].([]any); !ok {
		t.Errorf("enrolledMethods phải là mảng: %s", r.body)
	}
	// GET: server-scope vẫn đọc được
	if r := a.do("GET", base+"/members/"+srv+"/mfa", "", hdr); r.status != 200 || r.json()["scope"] != "server" || r.json()["mutable"] != false {
		t.Errorf("get server: %d %s", r.status, r.body)
	}
	// POST đơn
	r = a.do("POST", base+"/members/"+mid+"/mfa-required", `{"required":true}`, hdr)
	if r.status != 200 || r.json()["mfaRequired"] != true || r.json()["userId"] != uid || r.hdr.Get("Cache-Control") != "no-store" {
		t.Fatalf("bật: %d %s", r.status, r.body)
	}
	if r := a.do("GET", base+"/members/"+mid+"/mfa", "", hdr); r.json()["mfaRequired"] != true {
		t.Errorf("get sau bật: %s", r.body)
	}
	for name, b := range map[string]string{"thiếu": `{}`, "chuỗi": `{"required":"true"}`, "null": `{"required":null}`, "rác": `x`} {
		if r := a.do("POST", base+"/members/"+mid+"/mfa-required", b, hdr); r.status != 400 {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		} else if name != "rác" && !strings.Contains(r.body, `"required"`) {
			t.Errorf("%s: thiếu expression required: %s", name, r.body)
		}
	}
	if r := a.do("POST", base+"/members/"+srv+"/mfa-required", `{"required":true}`, hdr); r.status != 409 || !strings.Contains(r.body, "User is not scoped to this project") {
		t.Errorf("server-scope: %d %s", r.status, r.body)
	}
	if r := a.do("POST", base+"/members/khong-co/mfa-required", `{"required":true}`, hdr); r.status != 403 {
		t.Errorf("member lạ: %d", r.status)
	}
	if r := a.do("GET", base+"/members/khong-co/mfa", "", hdr); r.status != 403 {
		t.Errorf("get member lạ: %d", r.status)
	}
	if r := a.do("GET", "/admin/projects/khac/members/"+mid+"/mfa", "", hdr); r.status != 403 {
		t.Errorf("project lệch: %d", r.status)
	}
	// không Bearer
	for _, c := range [][3]string{{"GET", "/members/" + mid + "/mfa", ""}, {"POST", "/members/" + mid + "/mfa-required", `{"required":true}`},
		{"POST", "/members/mfa/query", `{"ids":["x"]}`}, {"POST", "/members/mfa-required", `{"items":[{"id":"x","required":true}]}`}} {
		if r := a.do(c[0], base+c[1], c[2], nil); r.status != 401 {
			t.Errorf("%s %s không Bearer: %d", c[0], c[1], r.status)
		}
	}

	// lô đọc: ok + 403 từng mục, id trùng gộp
	r = a.do("POST", base+"/members/mfa/query", `{"ids":["`+mid+`","`+srv+`","00000000-0000-4000-8000-0000000000aa","`+mid+`"]}`, hdr)
	res, _ := r.json()["results"].([]any)
	if r.status != 200 || len(res) != 3 || r.hdr.Get("Cache-Control") != "no-store" {
		t.Fatalf("query: %d %s", r.status, r.body)
	}
	if x := res[0].(map[string]any); x["ok"] != true || x["id"] != mid || x["userId"] != uid || x["mfaRequired"] != true || x["scope"] != "project" {
		t.Errorf("query[0]: %v", x)
	}
	if x := res[1].(map[string]any); x["ok"] != true || x["scope"] != "server" || x["mutable"] != false {
		t.Errorf("query[1]: %v", x)
	}
	if x := res[2].(map[string]any); x["ok"] != false || x["status"] != float64(403) || x["error"] == "" {
		t.Errorf("query[2]: %v", x)
	}
	for name, b := range map[string]string{"rỗng": `{"ids":[]}`, "thiếu": `{}`, "không mảng": `{"ids":"a"}`, "phần tử số": `{"ids":[1]}`, "id không phải UUID": `{"ids":["x"]}`,
		"quá 100": `{"ids":[` + strings.TrimSuffix(strings.Repeat(`"00000000-0000-4000-8000-0000000000aa",`, 101), ",") + `]}`} {
		if r := a.do("POST", base+"/members/mfa/query", b, hdr); r.status != 400 {
			t.Errorf("query %s: %d %s", name, r.status, r.body)
		}
	}

	// lô ghi: một mục lỗi không hủy lô
	r = a.do("POST", base+"/members/mfa-required", `{"items":[{"id":"`+mid+`","required":false},{"id":"`+srv+`","required":true},{"id":"`+mid+`"}]}`, hdr)
	res, _ = r.json()["results"].([]any)
	if r.status != 200 || len(res) != 2 {
		t.Fatalf("batch set: %d %s", r.status, r.body)
	}
	if x := res[0].(map[string]any); x["id"] != mid || x["ok"] != false || x["status"] != float64(400) {
		t.Errorf("mục trùng thiếu required thắng: %v", x)
	}
	if x := res[1].(map[string]any); x["ok"] != false || x["status"] != float64(409) {
		t.Errorf("server: %v", x)
	}
	r = a.do("POST", base+"/members/mfa-required", `{"items":[{"id":"`+mid+`","required":false}]}`, hdr)
	if x, _ := r.json()["results"].([]any); r.status != 200 || len(x) != 1 || x[0].(map[string]any)["ok"] != true || x[0].(map[string]any)["mfaRequired"] != false {
		t.Errorf("batch tắt: %d %s", r.status, r.body)
	}
	for name, b := range map[string]string{"rỗng": `{"items":[]}`, "thiếu": `{}`, "không mảng": `{"items":1}`, "mục không object": `{"items":["a"]}`, "thiếu id": `{"items":[{"required":true}]}`, "id không phải UUID": `{"items":[{"id":"x","required":true}]}`,
		"quá 100": `{"items":[` + strings.TrimSuffix(strings.Repeat(`{"id":"00000000-0000-4000-8000-0000000000aa","required":true},`, 101), ",") + `]}`} {
		if r := a.do("POST", base+"/members/mfa-required", b, hdr); r.status != 400 {
			t.Errorf("batch %s: %d %s", name, r.status, r.body)
		}
	}
}
