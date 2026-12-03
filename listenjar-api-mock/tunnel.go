package listenjarapimock

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"

	"github.com/coder/websocket"
)

// The tunnel's protocol, Wisp v1 (github.com/MercuryWorkshop/wisp-protocol),
// as the backend speaks it: binary frames of a type, a stream id (u32,
// little-endian) and a payload.
const (
	frameConnect  = 1
	frameData     = 2
	frameContinue = 3
	frameClose    = 4

	streamTCP = 1

	closeVoluntary    = 0x02
	closeNetworkError = 0x03
	closeInvalid      = 0x41
	closeRefused      = 0x44
	closeBlocked      = 0x48

	// DATA frames a stream takes before the client waits for a CONTINUE.
	window      = 128
	headerBytes = 5
	readBytes   = 32 << 10
	maxFrame    = 1 << 20
)

// hosts the tunnel reaches: this machine's, where the other mocks are. It
// never forwards anywhere else.
var hosts = map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true}

type tunnel struct {
	socket *websocket.Conn
	mu     sync.Mutex
	// Open streams by id, with the DATA frames each took since its last CONTINUE.
	streams map[uint32]*stream
}

type stream struct {
	conn  net.Conn
	taken int
}

// tunnel serves /wisp/, with no pass to ask for, as the backend in development.
func (server *Server) tunnel(writer http.ResponseWriter, request *http.Request) {
	socket, err := websocket.Accept(writer, request, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	socket.SetReadLimit(maxFrame)
	open := &tunnel{socket: socket, streams: map[uint32]*stream{}}
	defer open.closeAll()
	ctx := request.Context()
	open.send(ctx, frameContinue, 0, u32(window))
	for {
		kind, message, err := socket.Read(ctx)
		if err != nil {
			return
		}
		if kind != websocket.MessageBinary || len(message) < headerBytes {
			_ = socket.Close(websocket.StatusUnsupportedData, "Wisp frames only")
			return
		}
		id := binary.LittleEndian.Uint32(message[1:headerBytes])
		open.take(ctx, message[0], id, message[headerBytes:])
	}
}

func (open *tunnel) take(ctx context.Context, kind byte, id uint32, payload []byte) {
	switch kind {
	case frameConnect:
		open.connect(ctx, id, payload)
	case frameData:
		open.mu.Lock()
		each := open.streams[id]
		open.mu.Unlock()
		if each == nil {
			return
		}
		if _, err := each.conn.Write(payload); err != nil {
			open.end(ctx, id, closeNetworkError)
			return
		}
		each.taken++
		if each.taken >= window/2 {
			each.taken = 0
			open.send(ctx, frameContinue, id, u32(window))
		}
	case frameClose:
		open.end(ctx, id, 0)
	}
}

func (open *tunnel) connect(ctx context.Context, id uint32, payload []byte) {
	const hostAt = 3
	if len(payload) < hostAt+1 || id == 0 {
		open.send(ctx, frameClose, id, []byte{closeInvalid})
		return
	}
	port := binary.LittleEndian.Uint16(payload[1:hostAt])
	host := string(payload[hostAt:])
	if payload[0] != streamTCP || !hosts[host] {
		open.send(ctx, frameClose, id, []byte{closeBlocked})
		return
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(int(port))))
	if err != nil {
		open.send(ctx, frameClose, id, []byte{closeRefused})
		return
	}
	open.mu.Lock()
	open.streams[id] = &stream{conn: conn}
	open.mu.Unlock()
	go open.pass(ctx, id, conn)
}

// pass sends what the far end says to the client, until it's done.
func (open *tunnel) pass(ctx context.Context, id uint32, conn net.Conn) {
	buffer := make([]byte, readBytes)
	for {
		read, err := conn.Read(buffer)
		if read > 0 {
			open.send(ctx, frameData, id, buffer[:read])
		}
		if errors.Is(err, io.EOF) {
			open.end(ctx, id, closeVoluntary)
			return
		}
		if err != nil {
			open.end(ctx, id, closeNetworkError)
			return
		}
	}
}

// end closes stream id, telling the client why unless it asked.
func (open *tunnel) end(ctx context.Context, id uint32, reason byte) {
	open.mu.Lock()
	each := open.streams[id]
	delete(open.streams, id)
	open.mu.Unlock()
	if each == nil {
		return
	}
	_ = each.conn.Close()
	if reason != 0 {
		open.send(ctx, frameClose, id, []byte{reason})
	}
}

func (open *tunnel) closeAll() {
	open.mu.Lock()
	defer open.mu.Unlock()
	for id, each := range open.streams {
		_ = each.conn.Close()
		delete(open.streams, id)
	}
	_ = open.socket.CloseNow()
}

func (open *tunnel) send(ctx context.Context, kind byte, id uint32, payload []byte) {
	frame := make([]byte, headerBytes, headerBytes+len(payload))
	frame[0] = kind
	binary.LittleEndian.PutUint32(frame[1:], id)
	_ = open.socket.Write(ctx, websocket.MessageBinary, append(frame, payload...))
}

func u32(value uint32) []byte {
	return binary.LittleEndian.AppendUint32(nil, value)
}
