// Package esltest is a stand-in for FreeSWITCH in tests of the modules that
// handle calls: it takes what a module tells a call to do, notes it, and
// answers as the test says.
package esltest

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"callsign/models"
	"callsign/services/esl"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// DB is an empty database with the tables any call may read, and a tenant
// 1 (a.test) with the extensions 1001 and 1002.
func DB(t *testing.T, more ...interface{}) *gorm.DB {
	t.Helper()
	log.SetLevel(log.PanicLevel)
	name := strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
	db, err := gorm.Open(sqlite.Open("file:"+name+"?mode=memory&cache=private"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1) // each connection would have a database of its own
	tables := []interface{}{&models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.SettingValue{},
		&models.Extension{}, &models.ExtensionProfile{}, &models.CallEvent{}, &models.User{}, &models.VoicemailBox{},
		&models.VoicemailMessage{}, &models.RingGroup{}, &models.Queue{}, &models.IVRMenu{}, &models.Device{},
		&models.DeviceLine{}, &models.ClientRegistration{}, &models.MediaFile{}}
	if err := db.AutoMigrate(append(tables, more...)...); err != nil {
		t.Fatal(err)
	}
	Create(t, db, &models.Tenant{Name: "A", Domain: "a.test", Enabled: true, Settings: `{"country":"US","timezone":"UTC"}`},
		&models.Extension{TenantID: 1, Extension: "1001", Enabled: true}, &models.Extension{TenantID: 1, Extension: "1002", Enabled: true})
	return db
}

// Create saves rows.
func Create(t *testing.T, db *gorm.DB, rows ...interface{}) {
	t.Helper()
	for _, r := range rows {
		if err := db.Create(r).Error; err != nil {
			t.Fatalf("%T: %v", r, err)
		}
	}
}

// Vars are channel variables and headers, as modules read them
// ("Variable_digits").
type Vars map[string]string

// Phone answers for FreeSWITCH: the channel's variables once an application
// has run.
type Phone func(app, arg string) Vars

// Keys answers each question for digits with the next of keys, and hangs up
// when they run out, so a menu that never ends can't hang a test.
func Keys(variable string, keys ...string) Phone {
	return func(app, _ string) Vars {
		if app != "play_and_get_digits" {
			return nil
		}
		if len(keys) == 0 {
			return Vars{"hangup": "yes"}
		}
		k := keys[0]
		keys = keys[1:]
		return Vars{"Variable_" + variable: k}
	}
}

// Call puts one call through handle and returns the applications it was told
// to run, in order.
func Call(t *testing.T, info Vars, phone Phone, handle func(*esl.Call, *eventsocket.Event)) []string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	first := &eventsocket.Event{Header: eventsocket.EventHeader{"Unique-Id": "call-1", "Caller-Caller-Id-Number": "+14155550100",
		"Caller-Caller-Id-Name": "Ann", "Variable_domain_name": "a.test", "Variable_tenant_id": "1"}}
	for k, v := range info {
		first.Header[k] = v
	}
	handled := make(chan struct{})
	var once sync.Once
	go eventsocket.ListenAndServe(addr, func(conn *eventsocket.Connection) {
		once.Do(func() {
			defer close(handled)
			c := esl.NewCall(conn, first)
			handle(c, first)
			c.Close()
		})
	})
	var c net.Conn
	for i := 0; i < 400; i++ {
		if c, err = net.Dial("tcp", addr); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(20 * time.Second))

	event := func(lines ...string) {
		body := strings.Join(lines, "\n") + "\n\n"
		fmt.Fprintf(c, "Content-Length: %d\nContent-Type: text/event-plain\n\n%s", len(body), body)
	}
	var apps []string
	r := bufio.NewReader(c)
	for {
		hdr, cmd := map[string]string{}, ""
		for {
			l, err := r.ReadString('\n')
			if err != nil {
				t.Fatalf("the call's socket, after %q: %v", apps, err)
			}
			if l = strings.TrimRight(l, "\r\n"); l == "" {
				if cmd == "" {
					continue
				}
				break
			}
			if cmd == "" {
				cmd = l
			}
			k, v, _ := strings.Cut(l, ": ")
			hdr[strings.ToLower(k)] = v
		}
		fmt.Fprint(c, "Content-Type: command/reply\nReply-Text: +OK\n\n")
		if cmd == "exit" {
			break
		}
		if cmd != "sendmsg" {
			continue
		}
		app, arg := hdr["execute-app-name"], hdr["execute-app-arg"]
		apps = append(apps, strings.TrimSpace(app+" "+arg))
		var vars Vars
		if phone != nil {
			vars = phone(app, arg)
		}
		if vars["hangup"] != "" {
			event("Event-Name: CHANNEL_HANGUP")
			event("Event-Name: CHANNEL_HANGUP_COMPLETE")
			continue
		}
		if hdr["event-uuid"] != "" {
			done := []string{"Event-Name: CHANNEL_EXECUTE_COMPLETE", "Application-UUID: " + hdr["event-uuid"]}
			for k, v := range vars {
				done = append(done, k+": "+v)
			}
			event(done...)
		}
	}
	<-handled
	return apps
}

// Steps are the call's journey as the call record shows it, once what is
// saved in the background is there.
func Steps(t *testing.T, db *gorm.DB) []string {
	t.Helper()
	for last, same := int64(-1), 0; same < 3; time.Sleep(20 * time.Millisecond) {
		var n int64
		db.Model(&models.CallEvent{}).Count(&n)
		if n == last {
			same++
		} else {
			last, same = n, 0
		}
	}
	var out []string
	if err := db.Model(&models.CallEvent{}).Order("seq").Pluck("label", &out).Error; err != nil {
		t.Fatal(err)
	}
	return out
}

// Has reports whether an application was run with want somewhere in it.
func Has(apps []string, want string) bool {
	for _, a := range apps {
		if strings.Contains(a, want) {
			return true
		}
	}
	return false
}
