package servers

import (
	"context"
	"net"
	"slices"
	"strings"
	"testing"
)

func TestProfileAddress(t *testing.T) {
	at, from := profileAddress("Name             \texternal\nSIP-IP           \t10.0.0.11\nExt-SIP-IP       \t203.0.113.7\n" +
		"URL              \tsip:mod_sofia@203.0.113.7:5080\nBIND-URL         \tsip:mod_sofia@10.0.0.11:5080;maddr=10.0.0.11;transport=udp,tcp\n")
	if at != "10.0.0.11:5080" || !slices.Equal(from, []string{"10.0.0.11", "203.0.113.7"}) {
		t.Error(at, from)
	}
	if at, _ := profileAddress("Invalid Profile!"); at != "" {
		t.Error(at)
	}
}

func TestAnswersSIP(t *testing.T) {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := conn.LocalAddr().String()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, from, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			if strings.HasPrefix(string(buf[:n]), "OPTIONS sip:"+address) {
				conn.WriteTo([]byte("SIP/2.0 200 OK\r\n\r\n"), from)
			}
		}
	}()
	if !answersSIP(context.Background(), address) {
		t.Error("it answers")
	}
	conn.Close()
	if answersSIP(context.Background(), address) {
		t.Error("nothing is there")
	}
}
