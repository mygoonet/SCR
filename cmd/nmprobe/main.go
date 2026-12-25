// nmprobe — прямой зонд нативного хоста Контур.Плагина поверх native messaging.
//
// Chrome общается с хостом так: 4 байта длины (little-endian) + UTF-8 JSON.
// Хост запускается бинарником из манифеста NativeMessagingHosts, аргументов от
// Chrome не получает. Зонд нужен, чтобы увидеть ЧИСТАЯ ошибка хоста, без
// обёртки WidgetFaultError из виджета.
//
// Запуск в контейнере scr:
//
//	Xvfb :99 -screen 0 1920x1080x24 -nolisten tcp & sleep 2
//	DISPLAY=:99 /tmp/nmprobe_linux [путь к хосту]
package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

func writeMsg(w io.Writer, payload map[string]any) error {
	buf, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	var hdr [4]byte
	binary.LittleEndian.PutUint32(hdr[:], uint32(len(buf)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err = w.Write(buf)
	fmt.Printf("--> %s\n", buf)
	return err
}

func readMsg(r *bufio.Reader) (string, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return "", err
	}
	n := binary.LittleEndian.Uint32(hdr[:])
	if n == 0 || n > 32*1024*1024 {
		return "", fmt.Errorf("подозрная длина сообщения: %d", n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return "", err
	}
	return string(buf), nil
}

func main() {
	host := "/opt/kontur.plugin/kontur.plugin.host"
	if len(os.Args) > 1 {
		host = os.Args[1]
	}

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, host)
	cmd.Env = os.Environ()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		fmt.Println("stdin:", err)
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		fmt.Println("stdout:", err)
		return
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		fmt.Println("start:", err)
		return
	}
	fmt.Printf("host запущен: %s (pid %d)\n", host, cmd.Process.Pid)

	br := bufio.NewReader(stdout)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			msg, err := readMsg(br)
			if err != nil {
				fmt.Println("<-- поток закрыт:", err)
				return
			}
			if len(msg) > 1500 {
				msg = msg[:1500] + "…(обрезано)"
			}
			fmt.Printf("<-- %s\n", msg)
		}
	}()

	reqs := []map[string]any{
		{"type": "hello", "sessionId": 1, "commandId": 1},
		{"type": "crypto.getCryptoProviders", "sessionId": 1, "commandId": 2},
		{"type": "extension.info", "sessionId": 1, "commandId": 3},
		{"type": "cryptopro.carriers", "sessionId": 1, "commandId": 4},
	}
	for _, q := range reqs {
		if err := writeMsg(stdin, q); err != nil {
			fmt.Println("write:", err)
			break
		}
		time.Sleep(2 * time.Second)
	}

	time.Sleep(4 * time.Second)
	_ = stdin.Close()
	cancel()
	<-done
	if err := cmd.Wait(); err != nil {
		fmt.Println("wait:", err)
	}
	if s := strings.TrimSpace(stderr.String()); s != "" {
		if len(s) > 2000 {
			s = s[len(s)-2000:]
		}
		fmt.Println("STDERR:", s)
	}
}
