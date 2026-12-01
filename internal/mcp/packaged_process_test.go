package mcp

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type pendingPipeRead struct {
	mcpsdk.Connection
	started chan struct{}
	release chan struct{}
	err     error
}

func (p *pendingPipeRead) Read(context.Context) (jsonrpc.Message, error) {
	close(p.started)
	<-p.release
	return nil, p.err
}

func TestRevisionConnectionReadDuringClose(t *testing.T) {
	closedPipe := &os.PathError{Op: "read", Path: "|0", Err: os.ErrClosed}
	for _, tc := range []struct {
		name          string
		shutdown      bool
		readErr, want error
	}{
		{"descritor fechado durante o uso", false, closedPipe, closedPipe},
		{"leitura interrompida pelo fechamento", true, closedPipe, io.EOF},
		{"falha de leitura durante o fechamento", true, io.ErrUnexpectedEOF, io.ErrUnexpectedEOF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pipe := &pendingPipeRead{started: make(chan struct{}), release: make(chan struct{}), err: tc.readErr}
			cleanupErr := errors.New("falha ao limpar a revisão")
			conn := &revisionConnection{Connection: pipe, close: func() error { close(pipe.release); return cleanupErr }}
			result := make(chan error, 1)
			go func() { _, err := conn.Read(t.Context()); result <- err }()
			<-pipe.started
			if tc.shutdown {
				if err := conn.Close(); err != cleanupErr {
					t.Fatalf("fechamento: %v", err)
				}
			} else {
				close(pipe.release)
			}
			if err := <-result; err != tc.want {
				t.Fatalf("leitura: %v, esperado %v", err, tc.want)
			}
		})
	}
}
