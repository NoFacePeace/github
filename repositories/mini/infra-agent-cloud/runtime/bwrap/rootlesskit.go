package bwrap

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// prepareExecutionNetwork 为本轮准备 RootlessKit 状态目录。
func (r *BwrapRuntime) prepareExecutionNetwork() (string, error) {
	if !r.Config.NetworkIsolation {
		return "", nil
	}
	root, err := filepath.Abs(filepath.Join(r.Config.DataRoot, "networks"))
	if err != nil {
		return "", fmt.Errorf("resolve bwrap network directory: %w", err)
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", fmt.Errorf("create bwrap network directory: %w", err)
	}
	dir, err := os.MkdirTemp(root, "execution-")
	if err != nil {
		return "", fmt.Errorf("create execution network directory: %w", err)
	}
	return dir, nil
}

// wrapWithRootlessKit 在配置了网络隔离时，让 RootlessKit 在隔离网络中执行命令。
func (r *BwrapRuntime) wrapWithRootlessKit(networkDir, command string, args []string) (string, []string, error) {
	if networkDir == "" {
		return command, args, nil
	}
	rootlessKit, err := exec.LookPath("rootlesskit")
	if err != nil {
		return "", nil, fmt.Errorf("resolve rootlesskit executable: %w", err)
	}
	rootlessKitArgs := []string{
		"--net=slirp4netns",
		"--disable-host-loopback",
		"--copy-up=/etc",
		"--port-driver=none",
		"--state-dir=" + filepath.Join(networkDir, "rootlesskit"),
		command,
	}
	return rootlessKit, append(rootlessKitArgs, args...), nil
}
