package tunnel

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"
)

const maxTunnelFrameBytes = 1 << 20

// errFrameTooLarge 表示单帧超过 1 MiB 上限。
//
// 超限直接断链而不是回 status 后继续：bufio 无法在超限后可靠丢弃
// 剩余字节，继续读会把残余数据当新帧解析（规划 DD-5 已登记偏差）。
var errFrameTooLarge = errors.New("robotgateway tunnel: frame too large")

// readFrame 按行读取一帧，长度上限 maxTunnelFrameBytes。
//
// 用 ReadSlice 循环拼接而不是 ReadBytes：后者会把超长帧整段读进内存，
// 单个恶意客户端就能让进程吃掉数 GB。这里每读一段就校验上限。
func readFrame(reader *bufio.Reader) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := reader.ReadSlice('\n')
		buf = append(buf, chunk...)
		if len(buf) > maxTunnelFrameBytes {
			return nil, errFrameTooLarge
		}
		if err == nil {
			return buf, nil
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return nil, err
		}
	}
}

func (s *Server) writeJSON(conn net.Conn, value any) error {
	_ = conn.SetWriteDeadline(time.Now().Add(s.writeTimeout))
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(data) > maxTunnelFrameBytes {
		return errFrameTooLarge
	}
	_, err = conn.Write(append(data, '\n'))
	return err
}

func (s *Server) writeFrame(sc *sessionConn, frame []byte) error {
	if len(frame) > maxTunnelFrameBytes {
		return errFrameTooLarge
	}
	sc.writeMu.Lock()
	defer sc.writeMu.Unlock()
	_ = sc.conn.SetWriteDeadline(time.Now().Add(s.writeTimeout))
	_, err := sc.conn.Write(append(frame, '\n'))
	return err
}

func (s *Server) writeRaw(sc *sessionConn, value string) error {
	if !json.Valid([]byte(value)) {
		return fmt.Errorf("invalid tunnel JSON frame")
	}
	return s.writeFrame(sc, []byte(value))
}
