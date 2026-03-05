package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

const configPath = ".go-build.jsonc"

type Config struct {
	ProjectName  string   `json:"projectName"`
	Entry        string   `json:"entry"`
	OutputDir    string   `json:"outputDir"`
	InstallDir   string   `json:"installDir"`
	AllPlatforms []string `json:"allPlatforms"`
}

type Platform struct {
	OS   string
	Arch string
}

func (p Platform) String() string {
	return p.OS + "/" + p.Arch
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	args := os.Args[1:]
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		printHelp()
		return nil
	}

	cmd := strings.ToLower(args[0])
	cmdArgs := args[1:]

	switch cmd {
	case "init":
		return cmdInit(cmdArgs)
	case "deps":
		return cmdDeps()
	case "build":
		return cmdBuild(cmdArgs)
	case "linux":
		return cmdBuild([]string{"linux/amd64"})
	case "windows":
		return cmdBuild([]string{"windows/amd64"})
	case "install":
		return cmdInstall(cmdArgs)
	case "run":
		return cmdRun(cmdArgs)
	case "test":
		return runGoCmd("test", "-v", "./...")
	case "vet":
		return runGoCmd("vet", "./...")
	case "fmt":
		return runGoCmd("fmt", "./...")
	case "clean":
		return cmdClean()
	default:
		printHelp()
		return fmt.Errorf("unknown command: %s", cmd)
	}
}

func cmdInit(args []string) error {
	name := strings.TrimSpace(firstArgOrEmpty(args))
	if name == "" {
		wd, err := os.Getwd()
		if err != nil {
			return err
		}
		name = filepath.Base(wd)
	}

	if _, err := os.Stat("go.mod"); err == nil {
		fmt.Println("go.mod already exists, skip `go mod init`.")
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	} else if err := runGoCmd("mod", "init", name); err != nil {
		return err
	}

	if _, err := os.Stat(configPath); err == nil {
		fmt.Printf("%s already exists, skip generate.\n", configPath)
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	template := defaultConfigTemplate(name)
	if err := os.WriteFile(configPath, []byte(template), 0644); err != nil {
		return err
	}
	fmt.Printf("Generated config: %s\n", configPath)
	return nil
}

func cmdDeps() error {
	if err := runGoCmd("mod", "download"); err != nil {
		return err
	}
	return runGoCmd("mod", "tidy")
}

func cmdBuild(args []string) error {
	cfg, err := loadConfigWithDefaults()
	if err != nil {
		return err
	}

	entry := resolveEntry(cfg.Entry)
	projectName, err := resolveProjectName(cfg.ProjectName)
	if err != nil {
		return err
	}
	if err := ensureDir(cfg.OutputDir); err != nil {
		return err
	}

	available, err := listGoDistPlatforms()
	if err != nil {
		return err
	}
	requested, err := resolveBuildTargets(args, cfg, available)
	if err != nil {
		return err
	}

	for _, p := range requested {
		outName := binaryName(projectName, p.OS, p.Arch)
		outPath := filepath.Join(cfg.OutputDir, outName)
		fmt.Printf("Building %s -> %s\n", p.String(), outPath)
		if err := runGoBuild(entry, outPath, p.OS, p.Arch); err != nil {
			return err
		}
	}
	return nil
}

func cmdInstall(args []string) error {
	cfg, err := loadConfigWithDefaults()
	if err != nil {
		return err
	}
	projectName, err := resolveProjectName(cfg.ProjectName)
	if err != nil {
		return err
	}
	entry := resolveEntry(cfg.Entry)

	installDir := cfg.InstallDir
	if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
		installDir = strings.TrimSpace(args[0])
	}
	if installDir == "" {
		installDir = `c:\green`
	}
	if err := ensureDir(cfg.OutputDir); err != nil {
		return err
	}
	if err := ensureDir(installDir); err != nil {
		return err
	}

	current := Platform{OS: runtime.GOOS, Arch: runtime.GOARCH}
	srcName := binaryName(projectName, current.OS, current.Arch)
	srcPath := filepath.Join(cfg.OutputDir, srcName)

	if _, statErr := os.Stat(srcPath); errors.Is(statErr, fs.ErrNotExist) {
		fmt.Printf("Binary not found, building current platform first: %s\n", current.String())
		if err := runGoBuild(entry, srcPath, current.OS, current.Arch); err != nil {
			return err
		}
	} else if statErr != nil {
		return statErr
	}

	destName := projectName
	if current.OS == "windows" {
		destName += ".exe"
	}
	destPath := filepath.Join(installDir, destName)
	if err := copyFile(srcPath, destPath); err != nil {
		return err
	}
	fmt.Printf("Installed to: %s\n", destPath)
	return nil
}

func cmdRun(args []string) error {
	cfg, err := loadConfigWithDefaults()
	if err != nil {
		return err
	}
	projectName, err := resolveProjectName(cfg.ProjectName)
	if err != nil {
		return err
	}
	entry := resolveEntry(cfg.Entry)

	current := Platform{OS: runtime.GOOS, Arch: runtime.GOARCH}
	if err := ensureDir(cfg.OutputDir); err != nil {
		return err
	}
	binPath := filepath.Join(cfg.OutputDir, binaryName(projectName, current.OS, current.Arch))
	if err := runGoBuild(entry, binPath, current.OS, current.Arch); err != nil {
		return err
	}

	passThrough := splitAfterDoubleDash(args)
	return runExec(binPath, passThrough...)
}

func cmdClean() error {
	cfg, err := loadConfigWithDefaults()
	if err != nil {
		return err
	}
	if err := runGoCmd("clean"); err != nil {
		return err
	}
	if _, err := os.Stat(cfg.OutputDir); err == nil {
		if err := os.RemoveAll(cfg.OutputDir); err != nil {
			return err
		}
		fmt.Printf("Removed build directory: %s\n", cfg.OutputDir)
	}
	return nil
}

func printHelp() {
	fmt.Println("Usage:")
	fmt.Println("  go run main.go <command> [args]")
	fmt.Println("")
	fmt.Println("Commands:")
	fmt.Println("  help                 Show this help")
	fmt.Println("  init [name]          go mod init <name>; name empty uses current directory")
	fmt.Println("                       and generate .go-build.jsonc if missing")
	fmt.Println("  deps                 go mod download && go mod tidy")
	fmt.Println("  build [platform]     Build current platform by default")
	fmt.Println("  build all            Build all configured platforms")
	fmt.Println("  build <os/arch>      Example: build windows/amd64")
	fmt.Println("  build <os>           Build os/amd64 (windows/linux/darwin)")
	fmt.Println("  linux                Alias: build linux/amd64")
	fmt.Println("  windows              Alias: build windows/amd64")
	fmt.Println("  install [dir]        Install current platform binary to dir")
	fmt.Println("  run -- [args...]     Build current platform then run with passthrough args")
	fmt.Println("  test                 go test -v ./...")
	fmt.Println("  vet                  go vet ./...")
	fmt.Println("  fmt                  go fmt ./...")
	fmt.Println("  clean                go clean and remove outputDir")
	fmt.Println("")
	fmt.Printf("Config file: %s (JSONC with comments)\n", configPath)
}

func loadConfigWithDefaults() (Config, error) {
	cfg := Config{
		OutputDir:  "bin",
		InstallDir: `c:\green`,
	}

	content, err := os.ReadFile(configPath)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}

	plain := stripJSONC(string(content))
	if strings.TrimSpace(plain) == "" {
		return cfg, nil
	}
	if err := json.Unmarshal([]byte(plain), &cfg); err != nil {
		return cfg, fmt.Errorf("invalid %s: %w", configPath, err)
	}
	if strings.TrimSpace(cfg.OutputDir) == "" {
		cfg.OutputDir = "bin"
	}
	if strings.TrimSpace(cfg.InstallDir) == "" {
		cfg.InstallDir = `c:\green`
	}
	return cfg, nil
}

func resolveBuildTargets(args []string, cfg Config, available map[string]bool) ([]Platform, error) {
	target := "current"
	if len(args) > 0 {
		target = strings.ToLower(strings.TrimSpace(args[0]))
	}

	switch target {
	case "", "current":
		return []Platform{{OS: runtime.GOOS, Arch: runtime.GOARCH}}, nil
	case "all":
		platforms := cfg.AllPlatforms
		if len(platforms) == 0 {
			platforms = defaultAllPlatforms()
		}
		list := make([]Platform, 0, len(platforms))
		for _, item := range platforms {
			p, err := parsePlatform(item)
			if err != nil {
				return nil, err
			}
			if !available[p.String()] {
				continue
			}
			list = append(list, p)
		}
		if len(list) == 0 {
			return nil, errors.New("no available platforms from allPlatforms")
		}
		return list, nil
	case "windows", "linux", "darwin":
		return []Platform{{OS: target, Arch: "amd64"}}, nil
	default:
		p, err := parsePlatform(target)
		if err != nil {
			return nil, err
		}
		if !available[p.String()] {
			return nil, fmt.Errorf("platform not available in current Go toolchain: %s", p.String())
		}
		return []Platform{p}, nil
	}
}

func parsePlatform(s string) (Platform, error) {
	parts := strings.Split(strings.TrimSpace(s), "/")
	if len(parts) != 2 {
		return Platform{}, fmt.Errorf("invalid platform: %s (expected os/arch)", s)
	}
	p := Platform{
		OS:   strings.ToLower(parts[0]),
		Arch: strings.ToLower(parts[1]),
	}
	if !slices.Contains([]string{"windows", "linux", "darwin"}, p.OS) {
		return Platform{}, fmt.Errorf("unsupported os: %s", p.OS)
	}
	if !slices.Contains([]string{"386", "amd64", "arm64"}, p.Arch) {
		return Platform{}, fmt.Errorf("unsupported arch: %s", p.Arch)
	}
	return p, nil
}

func resolveEntry(configEntry string) string {
	entry := strings.TrimSpace(configEntry)
	if entry != "" {
		return entry
	}
	if _, err := os.Stat("main.go"); err == nil {
		return "main.go"
	}
	return "."
}

func resolveProjectName(configProject string) (string, error) {
	name := strings.TrimSpace(configProject)
	if name != "" {
		return name, nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return filepath.Base(wd), nil
}

func ensureDir(dir string) error {
	return os.MkdirAll(dir, 0755)
}

func runGoBuild(entry, output, goos, goarch string) error {
	cmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", output, entry)
	cmd.Env = append(os.Environ(),
		"GOOS="+goos,
		"GOARCH="+goarch,
		"CGO_ENABLED=0",
	)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func runGoCmd(args ...string) error {
	return runExec("go", args...)
}

func runExec(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	return cmd.Run()
}

func binaryName(projectName, goos, goarch string) string {
	name := fmt.Sprintf("%s-%s-%s", projectName, goos, goarch)
	if goos == "windows" {
		name += ".exe"
	}
	return name
}

func splitAfterDoubleDash(args []string) []string {
	for i, a := range args {
		if a == "--" {
			if i+1 >= len(args) {
				return nil
			}
			return args[i+1:]
		}
	}
	return nil
}

func listGoDistPlatforms() (map[string]bool, error) {
	var out bytes.Buffer
	cmd := exec.Command("go", "tool", "dist", "list")
	cmd.Stdout = &out
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	avail := make(map[string]bool)
	for _, line := range strings.Split(out.String(), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			avail[line] = true
		}
	}
	return avail, nil
}

func defaultAllPlatforms() []string {
	return []string{
		"windows/386",
		"windows/amd64",
		"windows/arm64",
		"linux/386",
		"linux/amd64",
		"linux/arm64",
		"darwin/386",
		"darwin/amd64",
		"darwin/arm64",
	}
}

func defaultConfigTemplate(projectName string) string {
	return fmt.Sprintf(`{
  // Output binary name prefix.
  "projectName": %q,

  // Go build entry package/file. If empty: main.go (if exists) else "."
  "entry": "",

  // Build artifact directory.
  "outputDir": "bin",

  // Default install target directory for "install".
  "installDir": "c:\\green",

  // Used by "build all". Non-available platforms in current toolchain are skipped.
  "allPlatforms": [
    "windows/386",
    "windows/amd64",
    "windows/arm64",
    "linux/386",
    "linux/amd64",
    "linux/arm64",
    "darwin/386",
    "darwin/amd64",
    "darwin/arm64"
  ]
}
`, projectName)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer func() {
		_ = out.Close()
	}()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Sync()
}

func firstArgOrEmpty(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

func stripJSONC(input string) string {
	var b strings.Builder
	b.Grow(len(input))

	inString := false
	inLineComment := false
	inBlockComment := false
	escaped := false

	for i := 0; i < len(input); i++ {
		ch := input[i]

		if inLineComment {
			if ch == '\n' {
				inLineComment = false
				b.WriteByte(ch)
			}
			continue
		}
		if inBlockComment {
			if ch == '*' && i+1 < len(input) && input[i+1] == '/' {
				inBlockComment = false
				i++
			}
			continue
		}

		if inString {
			b.WriteByte(ch)
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inString = false
			}
			continue
		}

		if ch == '"' {
			inString = true
			b.WriteByte(ch)
			continue
		}

		if ch == '/' && i+1 < len(input) {
			next := input[i+1]
			if next == '/' {
				inLineComment = true
				i++
				continue
			}
			if next == '*' {
				inBlockComment = true
				i++
				continue
			}
		}

		b.WriteByte(ch)
	}

	return b.String()
}
