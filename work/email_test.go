package main

import (
	"strings"
	"testing"
)

func TestAlertEmail(t *testing.T) {
	a := testApp()
	a.spawn = func(f func()) { f() }
	var sent []string
	a.mailer = func(e emailSettings, subject, body string) error {
		sent = append(sent, subject+"|"+body+"|"+e.To)
		return nil
	}
	a.set.Email = emailSettings{Enabled: true, Host: "smtp.example.com", Port: 465, User: "u@example.com", Password: "p", To: "to@example.com"}
	a.addAlert(priceAlert{Symbol: a.symbol, Price: 100, Cond: "cross", Once: true})
	a.checkAlerts(a.symbol, 90)
	a.checkAlerts(a.symbol, 110)
	if len(sent) != 1 || !strings.Contains(sent[0], "to@example.com") || !strings.Contains(sent[0], "100") {
		t.Fatalf("sent %v", sent)
	}
	a.set.Email.Enabled = false
	a.addAlert(priceAlert{Symbol: a.symbol, Price: 200, Cond: "cross", Once: true})
	a.checkAlerts(a.symbol, 190)
	a.checkAlerts(a.symbol, 210)
	if len(sent) != 1 {
		t.Fatalf("disabled email sent %v", sent)
	}
}

func TestEmailMessage(t *testing.T) {
	msg := string(emailMessage("a@example.com", "b@example.com, c@example.com", "警报 价格", "第一行\n第二行"))
	for _, want := range []string{"From: a@example.com", "To: b@example.com, c@example.com", "Subject: =?UTF-8?", "Content-Type: text/plain; charset=UTF-8"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("message lacks %q:\n%s", want, msg)
		}
	}
}

func TestEmailStaysLocal(t *testing.T) {
	local := settings{Email: emailSettings{Enabled: true, Host: "smtp.example.com", Password: "secret", To: "me@example.com"}}
	if got := machineOwn(settings{}, local); got.Email != local.Email {
		t.Fatalf("machineOwn email = %+v, want local %+v", got.Email, local.Email)
	}
}
