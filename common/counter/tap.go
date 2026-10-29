package counter

import (
	"io"
	"net"
	"sync/atomic"

	"github.com/InazumaV/V2bX/common/audit"
	"github.com/sagernet/sing/common/buf"
	"github.com/sagernet/sing/common/bufio"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/sagernet/sing/common/network"
)

// ConnTap counts a connection's bytes into its audit flow (common/audit) and ends the flow when the
// connection closes. Like ConnCounter it hands its counting to sing's copy when that unwraps it,
// so a zero-copy path counts too.
type ConnTap struct {
	network.ExtendedConn
	flow      audit.Flow
	closed    atomic.Bool
	readFunc  network.CountFunc
	writeFunc network.CountFunc
}

func NewConnTap(conn net.Conn, f audit.Flow) net.Conn {
	return &ConnTap{
		ExtendedConn: bufio.NewExtendedConn(conn),
		flow:         f,
		readFunc:     f.Up,
		writeFunc:    f.Down,
	}
}

func (c *ConnTap) Read(b []byte) (n int, err error) {
	n, err = c.ExtendedConn.Read(b)
	if n > 0 {
		c.flow.Up(int64(n))
	}
	return
}

func (c *ConnTap) Write(b []byte) (n int, err error) {
	n, err = c.ExtendedConn.Write(b)
	if n > 0 {
		c.flow.Down(int64(n))
	}
	return
}

func (c *ConnTap) ReadBuffer(buffer *buf.Buffer) error {
	err := c.ExtendedConn.ReadBuffer(buffer)
	if err != nil {
		return err
	}
	if buffer.Len() > 0 {
		c.flow.Up(int64(buffer.Len()))
	}
	return nil
}

func (c *ConnTap) WriteBuffer(buffer *buf.Buffer) error {
	n := int64(buffer.Len())
	err := c.ExtendedConn.WriteBuffer(buffer)
	if err != nil {
		return err
	}
	if n > 0 {
		c.flow.Down(n)
	}
	return nil
}

func (c *ConnTap) Close() error {
	err := c.ExtendedConn.Close()
	if c.closed.CompareAndSwap(false, true) {
		c.flow.Close()
	}
	return err
}

func (c *ConnTap) UnwrapReader() (io.Reader, []network.CountFunc) {
	return c.ExtendedConn, []network.CountFunc{c.readFunc}
}

func (c *ConnTap) UnwrapWriter() (io.Writer, []network.CountFunc) {
	return c.ExtendedConn, []network.CountFunc{c.writeFunc}
}

func (c *ConnTap) Upstream() any {
	return c.ExtendedConn
}

// PacketConnTap is ConnTap for a UDP session
type PacketConnTap struct {
	network.PacketConn
	flow      audit.Flow
	closed    atomic.Bool
	readFunc  network.CountFunc
	writeFunc network.CountFunc
}

func NewPacketConnTap(conn network.PacketConn, f audit.Flow) network.PacketConn {
	return &PacketConnTap{
		PacketConn: conn,
		flow:       f,
		readFunc:   f.Up,
		writeFunc:  f.Down,
	}
}

func (p *PacketConnTap) ReadPacket(buff *buf.Buffer) (destination M.Socksaddr, err error) {
	destination, err = p.PacketConn.ReadPacket(buff)
	if err != nil {
		return
	}
	p.flow.Up(int64(buff.Len()))
	return
}

func (p *PacketConnTap) WritePacket(buff *buf.Buffer, destination M.Socksaddr) error {
	n := buff.Len()
	if err := p.PacketConn.WritePacket(buff, destination); err != nil {
		return err
	}
	if n > 0 {
		p.flow.Down(int64(n))
	}
	return nil
}

func (p *PacketConnTap) Close() error {
	err := p.PacketConn.Close()
	if p.closed.CompareAndSwap(false, true) {
		p.flow.Close()
	}
	return err
}

func (p *PacketConnTap) UnwrapPacketReader() (network.PacketReader, []network.CountFunc) {
	return p.PacketConn, []network.CountFunc{p.readFunc}
}

func (p *PacketConnTap) UnwrapPacketWriter() (network.PacketWriter, []network.CountFunc) {
	return p.PacketConn, []network.CountFunc{p.writeFunc}
}

func (p *PacketConnTap) Upstream() any {
	return p.PacketConn
}
