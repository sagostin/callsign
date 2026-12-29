package models

import (
	"regexp"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// GORM replaces a false bool with a `default:` tag value on insert, so these
// columns must not carry one or disabled rows are stored as enabled.
func TestFalseBoolsSurviveInsert(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:bools?mode=memory&cache=private"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Gateway{}, &Tenant{}, &RoutingGrant{}, &SIPProfileSetting{}, &SIPProfileDomain{}, &SofiaGlobalSetting{}); err != nil {
		t.Fatal(err)
	}

	gw := Gateway{GatewayName: "gw", Enabled: false, Register: false}
	db.Create(&gw)
	var gotGW Gateway
	db.First(&gotGW, gw.ID)
	if gotGW.Enabled || gotGW.Register {
		t.Errorf("gateway stored enabled=%v register=%v, want false/false", gotGW.Enabled, gotGW.Register)
	}

	set := SIPProfileSetting{SettingName: "odbc-dsn", SettingValue: "$${dsn}", Enabled: false}
	db.Create(&set)
	var gotSet SIPProfileSetting
	db.First(&gotSet, set.ID)
	if gotSet.Enabled {
		t.Error("disabled profile setting stored as enabled")
	}

	dom := SIPProfileDomain{DomainName: "all", Alias: false, Parse: true}
	db.Create(&dom)
	var gotDom SIPProfileDomain
	db.First(&gotDom, dom.ID)
	if gotDom.Alias || !gotDom.Parse {
		t.Errorf("domain stored alias=%v parse=%v, want false/true", gotDom.Alias, gotDom.Parse)
	}
}

func TestFeatureCodeExpressionIsValidRegex(t *testing.T) {
	for _, fc := range []FeatureCode{{Code: "*82"}, {Code: "*1"}, {Code: "**"}, {Code: "*97", CodeRegex: `^\*97(\d+)$`}} {
		expr := fc.DialplanExpression()
		re, err := regexp.Compile(expr)
		if err != nil {
			t.Fatalf("%q -> %q does not compile: %v", fc.Code, expr, err)
		}
		if fc.CodeRegex == "" && (!re.MatchString(fc.Code) || re.MatchString(fc.Code+"1")) {
			t.Errorf("%q -> %q should match exactly the code", fc.Code, expr)
		}
	}
}
