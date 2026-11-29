package api

import (
	"testing"

	"yaji/internal/auth"
	"yaji/internal/model"
)

// TestTicketBindingMatchesActor 覆盖复审 P1：票据必须绑定仍有效的会话或访问令牌，
// 且当前请求凭证必须与票据记录一致。
func TestTicketBindingMatchesActor(t *testing.T) {
	uid := "usr_owner"
	other := "usr_other"
	sid := "ses_1"
	tid := "tok_1"

	sessionTicket := &model.Ticket{UserID: &uid, SessionID: &sid, IssuedVisibility: "private"}
	tokenTicket := &model.Ticket{UserID: &uid, AccessTokenID: &tid, IssuedVisibility: "private"}

	cookieActor := &auth.Actor{User: model.User{ID: uid}, AuthType: auth.AuthCookie, SessionID: sid}
	bearerActor := &auth.Actor{User: model.User{ID: uid}, AuthType: auth.AuthBearer, AccessTokenID: tid}
	otherCookie := &auth.Actor{User: model.User{ID: other}, AuthType: auth.AuthCookie, SessionID: sid}
	otherSession := &auth.Actor{User: model.User{ID: uid}, AuthType: auth.AuthCookie, SessionID: "ses_2"}
	otherBearer := &auth.Actor{User: model.User{ID: uid}, AuthType: auth.AuthBearer, AccessTokenID: "tok_2"}

	if !ticketBindingMatchesActor(cookieActor, sessionTicket) {
		t.Fatal("同一会话应匹配私有票据")
	}
	if !ticketBindingMatchesActor(bearerActor, tokenTicket) {
		t.Fatal("同一访问令牌应匹配私有票据")
	}
	if ticketBindingMatchesActor(nil, sessionTicket) {
		t.Fatal("匿名请求不应匹配私有票据")
	}
	if ticketBindingMatchesActor(otherCookie, sessionTicket) {
		t.Fatal("其他用户的会话不应匹配私有票据")
	}
	if ticketBindingMatchesActor(otherSession, sessionTicket) {
		t.Fatal("同用户但不同会话不应匹配私有票据（退出后旧会话失效）")
	}
	if ticketBindingMatchesActor(otherBearer, tokenTicket) {
		t.Fatal("同用户但不同访问令牌不应匹配私有票据")
	}
	if ticketBindingMatchesActor(cookieActor, tokenTicket) {
		t.Fatal("Cookie 凭证不应匹配仅绑定访问令牌的票据")
	}
}
