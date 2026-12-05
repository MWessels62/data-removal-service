package email

import (
	"context"
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/drumandbytes/delistd/internal/broker"
	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/template"
)

func TestSendCheckSendsOnlyNameAndEmailAndRecordsACheck(t *testing.T) {
	eng, err := template.NewEngine()
	if err != nil {
		t.Fatal(err)
	}
	np := config.NamedProfile{ID: "thandi", Profile: config.Profile{
		FirstName: "Thandi", LastName: "Testperson", Email: "thandi@example.invalid",
		Address: "1 Test Street", City: "Cape Town", ZipCode: "8001", Phone: "+27 21 000 0000",
		DateOfBirth: "1990-01-01", AdditionalEmails: []string{"old.thandi@example.invalid"},
	}}
	b := broker.Broker{ID: "za-bureau", Name: "ZA Bureau", Email: "io@bureau.example", Countries: []string{"ZA"}}

	addr, data := recordingSMTPServer(t)
	host, portStr, _ := net.SplitHostPort(addr)
	port, _ := strconv.Atoi(portStr)
	s := NewSMTPSender(config.SMTPConfig{Host: host, Port: port, UseTLS: new(false)}, "thandi@example.invalid")

	rec, err := SendCheck(context.Background(), s, eng, np, "thandi@example.invalid", b)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Stage != history.StageCheck || rec.Template != template.CheckPOPIA || rec.Status != history.StatusSent || rec.BrokerID != "za-bureau" {
		t.Fatalf("unexpected record: %+v", rec)
	}
	msg := <-data
	if !strings.Contains(msg, "POPIA section 23(1)(a) request") || !strings.Contains(msg, "Thandi Testperson") || !strings.Contains(msg, "thandi@example.invalid") {
		t.Fatalf("the POPIA check wasn't what went out:\n%s", msg)
	}
	for _, private := range []string{"1 Test Street", "Cape Town", "8001", "+27 21", "1990-01-01", "old.thandi"} {
		if strings.Contains(msg, private) {
			t.Errorf("the check sent %q", private)
		}
	}

	// The removal path through the same function is unchanged. (The recording
	// server takes one connection, so the second send gets its own.)
	addr2, data2 := recordingSMTPServer(t)
	host2, portStr2, _ := net.SplitHostPort(addr2)
	port2, _ := strconv.Atoi(portStr2)
	s2 := NewSMTPSender(config.SMTPConfig{Host: host2, Port: port2, UseTLS: new(false)}, "thandi@example.invalid")
	rec, err = SendRemoval(context.Background(), s2, eng, "gdpr", np, "thandi@example.invalid", b)
	if err != nil || rec.Stage != history.StageRemove || rec.Template != "gdpr" {
		t.Fatalf("removal record: %+v %v", rec, err)
	}
	if msg := <-data2; !strings.Contains(msg, "1 Test Street") {
		t.Error("a removal request still carries the full profile")
	}
}
