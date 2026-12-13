package dockercli

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/devkube"
)

func TestVetDocker(t *testing.T) {
	t.Parallel()

	copyDir, caches := "/make/copy", []string{"/home/me/go/pkg/mod", "/home/me/Library/Caches/go-build"}

	for cmd, ok := range map[string]bool{
		"run --rm -v /make/copy:/app -w /app img make test":            true,
		"run --rm -v ./:/var/www/html img":                             true,
		"run --rm -v=/make/copy/sub:/x img":                            true,
		"run --rm -v/make/copy:/x img":                                 true,
		"run --rm -v cache-vol:/root/.cache img":                       true,
		"run --rm -v /home/me/go/pkg/mod:/go/pkg/mod img":              true,
		"run --rm --mount type=bind,source=/make/copy,target=/app img": true,
		"run --rm --env-file .env -e A=b -u 501:20 img":                true,
		"run --rm -it --name x -p 8080:80 img sh":                      true,
		"build -t img -f Dockerfile .":                                 true,
		"pull img":                                                     true,
		"images":                                                       true,
		"run --rm -v /home/me/go:/go img":                              false,
		"run --rm -v /Users/me:/host img":                              false,
		"run --rm -v /var/run/docker.sock:/var/run/docker.sock img":    false,
		"run --rm -v ../:/x img":                                       false,
		"run --rm --mount type=bind,src=/etc,dst=/x img":               false,
		"run --rm --env-file /home/me/.env img":                        false,
		"run --rm --privileged img":                                    false,
		"run --rm --pid=host img":                                      false,
		"run --rm --network host img":                                  false,
		"run --rm --net=host img":                                      false,
		"run --rm --cap-add SYS_ADMIN img":                             false,
		"run --rm --volumes-from other img":                            false,
		"run --rm --device /dev/x img":                                 false,
		"run --rm --security-opt seccomp=unconfined img":               false,
		"compose up":                     false,
		"cp c:/x /home/me/x":             false,
		"volume create --opt device=/ v": false,
		"login":                          false,
		"--context remote run img":       false,
		"-H tcp://x:2375 ps":             false,
		"build -o /home/me/out .":        false,
		"build --output type=local,dest=/home/me/out .":   false,
		"build --output type=local,dest=/make/copy/out .": true,
		"build --ssh default .":                           false,
		"build --secret id=x,src=/home/me/s .":            false,
		"":                                                false,
		"run -itv /etc:/x img":                            false,
		"run -c 1 -v /etc:/x img":                         false,
		"run -v ..:/x img":                                false,
		`run --mount type=bind,"source=/etc",dst=/x img`:  false,
		"run --mount type=bind,SOURCE=/etc,dst=/x img":    false,
		"run --mount src=/make/copy,src=/etc,dst=/x img":  false,
		`run --mount "src=/etc img`:                       false,

		"run --use-api-socket img":                                   false,
		"create --use-api-socket img":                                false,
		"run --use-api-socket=true img":                              false,
		"run --volume-driver local -v v:/x img":                      false,
		"run --volume-driver=local img":                              false,
		"run --mount type=volume,src=v,volume-opt=o=bind,dst=/x img": false,
		"run --mount type=volume,src=v,Volume-Opt=device=/etc img":   false,
		`run --mount type=volume,src=v,"volume-opt=device=/etc" img`: false,
		"run --mount src=v,volume-driver=local,dst=/x img":           false,
		`create --mount src=v,"VOLUME-DRIVER=local" img`:             false,
		"run --mount type=volume,source=v,target=/x img":             true,
		"run --mount type=bind,type=volume,src=v,dst=/x img":         true,
		"run --mount type=volume,type=bind,src=/etc,dst=/x img":      false,
		"run --mount type=volume,src=../../etc,dst=/x img":           false,
		"run --dns-opt x img":                                        false,
		"run --net-alias x img":                                      false,
		"run --unknown img":                                          false,
		"run -itz img":                                               false,
		"run -zv /make/copy:/x img":                                  false,
		"run --network name=host img":                                false,
		"run --net name=host,alias=x img":                            false,
		`run --network "name=host" img`:                              false,
		"run --network name=bridge img":                              true,
		"run -dit -P -q --init --read-only --rm img":                 true,
		"run --add-host h:1.2.3.4 --platform linux/amd64 img":        true,
		"run -v ./:/var/www/html:delegated img":                      true,
		"run --mount type=bind,source=./,target=/app img":            true,
		"-D run img":            true,
		"-Dlinfo run img":       true,
		"-Dl info run img":      true,
		"-l=info --debug ps":    true,
		"--log-level=info ps":   true,
		"-Htcp://host run img":  false,
		"-H=tcp://host run img": false,
		"--host=tcp://host ps":  false,
		"-DHtcp://host run img": false,
		"-cname run img":        false,
		"-c name ps":            false,
		"--context=name ps":     false,
		"--config /x ps":        false,
		"--config=/x ps":        false,
		"--tls ps":              false,
		"--tlsverify=true ps":   false,
		"--tlscacert /x ps":     false,
		"--tlscert=/x ps":       false,
		"--tlskey /x ps":        false,

		"build /home/me/dir":                               false,
		"build -":                                          false,
		"build https://host.test/r.git":                    false,
		"build git@host.test:r":                            false,
		"build":                                            false,
		"build . /home/me/dir":                             false,
		"build -- /home/me/dir":                            false,
		"buildx build /home/me/dir":                        false,
		"image build /home/me/dir":                         false,
		"build --build-context x=/home/me .":               false,
		"buildx build --build-context=x=/home/me .":        false,
		"image build --build-context x=. .":                false,
		"build --builder remote .":                         false,
		"buildx --builder remote build .":                  false,
		"build -f /home/me/Dockerfile .":                   false,
		"build -f/home/me/Dockerfile .":                    false,
		"build -qf../Dockerfile .":                         false,
		"buildx build --file=/home/me/Dockerfile .":        false,
		"image build -f=../Dockerfile .":                   false,
		"build -f - .":                                     true,
		"build -o/home/me/out .":                           false,
		`build -o type=local,"dest=/home/me/out" .`:        false,
		"build --output type=local,DEST=/home/me/out .":    false,
		"build --iidfile=/home/me/id .":                    false,
		"build --metadata-file /home/me/m .":               false,
		"build --cache-from type=local,src=/home/me/c .":   false,
		"build --cache-from TYPE=Local,src=/make/copy/c .": false,
		"build --cache-from img:tag .":                     true,
		"build --network host .":                           false,
		"build --load .":                                   false,
		"buildx build --push .":                            false,
		"build -qt img --platform linux/amd64 --pull .":    true,
		"build --build-arg A=b --add-host h:1.2.3.4 .":     true,
		"buildx build --target x --progress=plain .":       true,
		"image build -t img .":                             true,
		"buildx ls":                                        true,
		"buildx version":                                   true,
		"buildx bake":                                      false,
		"buildx create --driver remote":                    false,
		"image ls":                                         true,
		"image rm img":                                     true,
		"image save -o /home/me/x img":                     false,

		"exec c make test":                  true,
		"exec -it -u 1 -w /app -e A=b c sh": true,
		"exec --env-file .env c sh":         true,
		"exec --env-file /home/me/.env c":   false,
		"exec --privileged c sh":            false,
		"exec --privileged=true c sh":       false,
		"exec -it --privileged c sh":        false,
		"exec -itz c sh":                    false,
		"exec -u":                           false,
		"exec -it":                          false,
		"container exec --privileged c sh":  false,
		"container exec -it c sh":           false,

		"run --device-cgroup-rule a img":    false,
		"run --device-cgroup-rule=a img":    false,
		"create --device-cgroup-rule a img": false,
		"create --device-cgroup-rule=a img": false,
		"run -- img":                        true,
		"create -- img":                     true,
		"exec -- c sh":                      true,
		"run --privileged -- img":           false,
		"exec --privileged -- c sh":         false,
		"exec --":                           false,

		"build --output type=registry .":                false,
		"build --output type=image,push=true .":         false,
		"build --output type=image,push= .":             false,
		`build --output type=image,"push=true" .`:       false,
		"build --output TYPE=Registry .":                false,
		"build --output type=image,PUSH=1 .":            false,
		"build -otype=registry .":                       false,
		"buildx build --output type=image,push=true .":  false,
		"build --output type=image,push=false .":        true,
		"build --output type=docker .":                  true,
		"build --output type=docker,context=x .":        false,
		`build --output type=docker,"context=x" .`:      false,
		"build --output type=docker,CONTEXT=x .":        false,
		"build -o type=docker,context=x .":              false,
		"buildx build --output type=docker,context=x .": false,
	} {
		err := VetDocker(strings.Fields(cmd), copyDir, copyDir, caches)
		if (err == nil) != ok {
			t.Errorf("%q: %v, want ok=%t", cmd, err, ok)
		}

		if err != nil && !errors.Is(err, devkube.ErrArg) {
			t.Errorf("%q: %v is not ErrArg", cmd, err)
		}
	}
}

func TestVetDockerSymlinks(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	copyDir, outside, alias := filepath.Join(root, "copy"), filepath.Join(root, "outside"), filepath.Join(root, "alias")
	sub := filepath.Join(copyDir, "sub")

	for _, d := range []string{sub, filepath.Join(copyDir, "ctx"), outside} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	dockerfile := filepath.Join(outside, "Dockerfile")
	if err := os.WriteFile(dockerfile, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	for link, to := range map[string]string{
		filepath.Join(copyDir, "out"):               outside,
		filepath.Join(copyDir, "df"):                dockerfile,
		filepath.Join(copyDir, "ctx", "Dockerfile"): dockerfile,
		filepath.Join(copyDir, "in"):                sub,
		filepath.Join(copyDir, "gone"):              filepath.Join(copyDir, "none"),
		alias:                                       copyDir,
	} {
		if err := os.Symlink(to, link); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		copyDir, cwd, cmd string
		ok                bool
	}{
		{copyDir, copyDir, "run -v ./out:/x img", false},
		{copyDir, copyDir, "run --mount type=bind,source=./out,dst=/x img", false},
		{copyDir, copyDir, "run -v " + copyDir + "/out/new:/x img", false},
		{copyDir, copyDir, "run -v ./out/..:/x img", false},
		{copyDir, copyDir, "run -v ./none/../out:/x img", false},
		{copyDir, sub, "run -v ../out:/x img", false},
		{copyDir, copyDir, "run -v ./gone:/x img", false},
		{copyDir, copyDir, "build out", false},
		{copyDir, sub, "build ../out", false},
		{copyDir, copyDir, "build -f df .", false},
		{copyDir, copyDir, "build ctx", false},
		{copyDir, copyDir, "run -v ./in:/x img", true},
		{copyDir, sub, "run -v ../in:/x img", true},
		{copyDir, copyDir, "build .", true},
		{alias, alias, "run -v ./sub:/x img", true},
		{alias, sub, "run -v " + sub + ":/x img", true},
	} {
		if err := VetDocker(strings.Fields(tc.cmd), tc.copyDir, tc.cwd, nil); (err == nil) != tc.ok {
			t.Errorf("%q in %s: %v, want ok=%t", tc.cmd, tc.cwd, err, tc.ok)
		}
	}
}

func TestNarrowGoPath(t *testing.T) {
	t.Parallel()

	const gopath, gomod = "/home/me/go", "/home/me/go/pkg/mod"

	for _, tc := range []struct{ in, gopath, gomod, want string }{
		{
			"run --rm --mount type=bind,source=/home/me/go,target=/home/me/go,consistency=delegated img make",
			gopath, gomod,
			"run --rm --mount type=bind,source=/home/me/go/pkg/mod,target=/home/me/go/pkg/mod,consistency=delegated img make",
		},
		{"run --rm -v /home/me/go:/go img", gopath, gomod, "run --rm -v /home/me/go/pkg/mod:/go/pkg/mod img"},
		{"run --rm -v /home/me/go/:/go:ro img", gopath, gomod, "run --rm -v /home/me/go/pkg/mod:/go/pkg/mod:ro img"},
		{"run --rm -v/home/me/go:/go img", gopath, gomod, "run --rm -v/home/me/go/pkg/mod:/go/pkg/mod img"},
		{"run --rm --volume=/home/me/go:/go img", gopath, gomod, "run --rm --volume=/home/me/go/pkg/mod:/go/pkg/mod img"},
		{
			"run --rm --mount=type=bind,src=/home/me/go,dst=/go img",
			gopath, gomod,
			"run --rm --mount=type=bind,src=/home/me/go/pkg/mod,dst=/go/pkg/mod img",
		},
		{"create -v /home/me/go:/go img", gopath, gomod, "create -v /home/me/go/pkg/mod:/go/pkg/mod img"},
		{"-D run -v /home/me/go:/go img", gopath, gomod, "-D run -v /home/me/go/pkg/mod:/go/pkg/mod img"},
		{"run -v /home/me/go/src:/go/src img", gopath, gomod, "run -v /home/me/go/src:/go/src img"},
		{"run -v /home/me/go/pkg/mod:/go/pkg/mod img", gopath, gomod, "run -v /home/me/go/pkg/mod:/go/pkg/mod img"},
		{"run -v /home/me/go img", gopath, gomod, "run -v /home/me/go img"},
		{"run -v /home/me/go:/go img", gopath, "/home/me/cache/mod", "run -v /home/me/go:/go img"},
		{"run -v /home/me/go:/go img", gopath, gopath, "run -v /home/me/go:/go img"},
		{"run -v /home/me/go:/go img", "", gomod, "run -v /home/me/go:/go img"},
		{"run -v /home/me/go:/go img", gopath, "", "run -v /home/me/go:/go img"},
		{"exec -v /home/me/go:/go c", gopath, gomod, "exec -v /home/me/go:/go c"},
		{"build -v /home/me/go:/go .", gopath, gomod, "build -v /home/me/go:/go ."},
		{"run img -v /home/me/go:/go", gopath, gomod, "run img -v /home/me/go:/go"},
		{"run -e A=-v -v /home/me/go:/go img", gopath, gomod, "run -e A=-v -v /home/me/go/pkg/mod:/go/pkg/mod img"},
		{"", gopath, gomod, ""},
	} {
		in := strings.Fields(tc.in)
		keep := slices.Clone(in)

		if got := strings.Join(NarrowGoPath(in, tc.gopath, tc.gomod), " "); got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.in, got, tc.want)
		}

		if !slices.Equal(in, keep) {
			t.Errorf("%q: the input changed to %q", tc.in, in)
		}
	}
}

func TestDropTTY(t *testing.T) {
	t.Parallel()

	for cmd, want := range map[string]string{
		"run -it img":           "run -i img",
		"run -ti img":           "run -i img",
		"run -t img":            "run img",
		"run --tty img":         "run img",
		"run -itd img":          "run -id img",
		"exec -it c sh":         "exec -i c sh",
		"create -it img":        "create -i img",
		"run -i img":            "run -i img",
		"run --rm img":          "run --rm img",
		"-D run -it img":        "-D run -i img",
		"run -e T=-t img":       "run -e T=-t img",
		"run -eT=-t -it img":    "run -eT=-t -i img",
		"run --name t -it img":  "run --name t -i img",
		"run img cmd -t":        "run img cmd -t",
		"run -it img make -it":  "run -i img make -it",
		"build -t tag .":        "build -t tag .",
		"ps -a":                 "ps -a",
		"":                      "",
		"run":                   "run",
		"run -v /a:/b -it img":  "run -v /a:/b -i img",
		"--log-level debug run": "--log-level debug run",
		"run -itv a:/b img":     "run -iv a:/b img",
		"run -tva:/b img":       "run -va:/b img",
		"run -t=false img":      "run -t=false img",
		"run -it -- img":        "run -i -- img",
	} {
		in := strings.Fields(cmd)
		keep := append([]string(nil), in...)

		got := strings.Join(DropTTY(in), " ")
		if got != want {
			t.Errorf("%q: got %q, want %q", cmd, got, want)
		}

		if strings.Join(in, " ") != strings.Join(keep, " ") {
			t.Errorf("%q: the input changed to %q", cmd, in)
		}
	}
}

func TestFreshVolumes(t *testing.T) {
	t.Parallel()

	for cmd, want := range map[string]string{
		"run -v c:/c img":                     "run -v p-c:/c img",
		"create -vc:/c:ro img":                "create -vp-c:/c:ro img",
		"run -itv c:/c img":                   "run -itv p-c:/c img",
		"run -c 2 -v c:/c img":                "run -c 2 -v p-c:/c img",
		"run --volume=c.1_x:/c img":           "run --volume=p-c.1_x:/c img",
		"run --mount Source=c,dst=/c img":     "run --mount Source=p-c,dst=/c img",
		"run --mount=type=volume,SRC=c img":   "run --mount=type=volume,SRC=p-c img",
		`run --mount "src=c",dst=/c img`:      "run --mount src=p-c,dst=/c img",
		"run --mount type=bind,src=c img":     "run --mount type=bind,src=c img",
		"run --mount type=tmpfs,dst=/c img":   "run --mount type=tmpfs,dst=/c img",
		"run -v /h:/c -v ./x:/d -v /anon img": "run -v /h:/c -v ./x:/d -v /anon img",
		"run img -v c:/c":                     "run img -v c:/c",
		"exec -v c:/c x":                      "exec -v c:/c x",
	} {
		in := strings.Fields(cmd)
		keep := slices.Clone(in)

		if got := strings.Join(FreshVolumes(in, "p-"), " "); got != want {
			t.Errorf("%q: got %q, want %q", cmd, got, want)
		}

		if !slices.Equal(in, keep) {
			t.Errorf("%q: the input changed to %q", cmd, in)
		}
	}
}

func TestLabelDocker(t *testing.T) {
	t.Parallel()

	const added = "--label dev.patrol.make=1 --label patrol.make.run=r1 --env GIT_TERMINAL_PROMPT=0"

	for cmd, want := range map[string]string{
		"run --rm img make":                   "run " + added + " --rm img make",
		"create --name x img":                 "create " + added + " --name x img",
		"-D run img":                          "-D run " + added + " img",
		"-Dlinfo run img":                     "-Dlinfo run " + added + " img",
		"--log-level debug run img":           "--log-level debug run " + added + " img",
		"-l info run img":                     "-l info run " + added + " img",
		"--log-level=debug create img":        "--log-level=debug create " + added + " img",
		"ps -a":                               "ps -a",
		"build -t x .":                        "build -t x .",
		"-D ps":                               "-D ps",
		"exec c run":                          "exec c run",
		"":                                    "",
		"--context remote run img":            "--context remote run img",
		"run":                                 "run " + added,
		"run -- img":                          "run " + added + " -- img",
		"-v":                                  "-v",
		"network create run":                  "network create run",
		"run -v /make/copy:/app img echo run": "run " + added + " -v /make/copy:/app img echo run",
	} {
		in := strings.Fields(cmd)
		keep := append([]string(nil), in...)

		got := strings.Join(LabelDocker(in, "r1"), " ")
		if got != want {
			t.Errorf("%q: got %q, want %q", cmd, got, want)
		}

		if strings.Join(in, " ") != strings.Join(keep, " ") {
			t.Errorf("%q: the input changed to %q", cmd, in)
		}
	}
}
