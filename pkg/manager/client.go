package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"

	"fbx/pkg/config"
)

const Socket = "/run/fbx/manager.sock"

type Request struct {
	Action string
	Name   string
	ID     string
	All    bool
	Spec   config.VM
	CIDR   string
}
type Instance struct {
	Name, ID, IP, CIDR, MAC string
	UID                     int
	Spec                    config.VM
	Running                 bool
}
type Subnet struct {
	Name, CIDR, Bridge string
	UID                int
}
type Response struct {
	Error    string
	Missing  bool
	VM       Instance
	VMs      []Instance
	Networks []Subnet
}

func Call(ctx context.Context, r Request) (Response, error) {
	var response Response
	data, err := json.Marshal(r)
	if err != nil {
		return response, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "http://localhost/manage", bytes.NewReader(data))
	if err != nil {
		return response, err
	}
	t := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", Socket)
	}}
	defer t.CloseIdleConnections()
	res, err := t.RoundTrip(req)
	if err != nil {
		return response, fmt.Errorf("connect to fbx service: %w", err)
	}
	defer res.Body.Close()
	if err = json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&response); err != nil {
		return response, err
	}
	if response.Missing {
		return response, os.ErrNotExist
	}
	if response.Error != "" {
		return response, fmt.Errorf("%s", response.Error)
	}
	return response, nil
}
