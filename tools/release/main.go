// Command release builds, packages, signs and verifies the files of a Nuntius
// version. It uploads nothing.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"nuntius/internal/release"
)

const usage = `usage: go run ./tools/release <command> [options]

  build    -out DIR [-targets linux/amd64,...] [-allow-modified]
  deb      -dist DIR [-arch amd64,arm64]            needs dpkg-deb
  rpm      -dist DIR [-arch amd64,arm64]            needs rpmbuild
  formula  -dist DIR -out DIR [-base-url URL]       Homebrew
  winget   -dist DIR -out DIR [-base-url URL]       WinGet
  verify   -dist DIR [-allowed-signers FILE]
  sign     -dist DIR -key FILE

Run it from the root of the repository. Signing comes after deb and rpm, because
a signed release cannot change.`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	options := flag.NewFlagSet(args[0], flag.ContinueOnError)
	commands := map[string]func(*flag.FlagSet, []string) error{
		"build": runBuild, "deb": runDeb, "rpm": runRPM, "formula": runFormula, "winget": runWinget, "verify": runVerify, "sign": runSign,
	}
	command, ok := commands[args[0]]
	if !ok {
		return fmt.Errorf("unknown command %q\n%s", args[0], usage)
	}
	return command(options, args[1:])
}

func parse(options *flag.FlagSet, args []string) error {
	if err := options.Parse(args); err != nil {
		return err
	}
	if options.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", options.Arg(0))
	}
	return nil
}

func runBuild(options *flag.FlagSet, args []string) error {
	out := options.String("out", "dist", "new or empty directory for the release files")
	list := options.String("targets", "", "comma-separated subset of os/arch pairs")
	allowModified := options.Bool("allow-modified", false, "build a tree with uncommitted changes and mark the result")
	if err := parse(options, args); err != nil {
		return err
	}
	targets, err := parseTargets(*list)
	if err != nil {
		return err
	}
	if err := checkToolchain(); err != nil {
		return err
	}
	s, err := readSource(".", *allowModified)
	if err != nil {
		return err
	}
	if err := s.build(*out, targets); err != nil {
		return err
	}
	return describe(*out, "")
}

func packageOptions(options *flag.FlagSet, args []string) (dist, arch string, err error) {
	options.StringVar(&dist, "dist", "dist", "directory with the release files")
	options.StringVar(&arch, "arch", "amd64,arm64", "comma-separated architectures")
	return dist, arch, parse(options, args)
}

func runDeb(options *flag.FlagSet, args []string) error {
	dist, arch, err := packageOptions(options, args)
	if err != nil {
		return err
	}
	return addPackages(dist, ".", arch, buildDeb)
}

func runRPM(options *flag.FlagSet, args []string) error {
	dist, arch, err := packageOptions(options, args)
	if err != nil {
		return err
	}
	return addPackages(dist, ".", arch, buildRPM)
}

// catalog writes files that name the archives of a verified release.
func catalog(options *flag.FlagSet, args []string, render func(release.Release, string) (map[string]string, error)) error {
	dist := options.String("dist", "dist", "directory with the release files")
	out := options.String("out", "", "directory for the result")
	base := options.String("base-url", "", "where the archives are, by default the GitHub release")
	signers := options.String("allowed-signers", "", "OpenSSH allowed_signers file with trusted release keys")
	if err := parse(options, args); err != nil {
		return err
	}
	if *out == "" {
		return errors.New("-out is required")
	}
	r, err := release.Open(*dist, *signers)
	if err != nil {
		return err
	}
	if err := r.Verify(); err != nil {
		return err
	}
	files, err := render(r, *base)
	if err != nil {
		return err
	}
	return writeTexts(*out, files)
}

func runFormula(options *flag.FlagSet, args []string) error {
	return catalog(options, args, func(r release.Release, base string) (map[string]string, error) {
		text, err := homebrewFormula(r, base)
		return map[string]string{"nuntius.rb": text}, err
	})
}

func runWinget(options *flag.FlagSet, args []string) error {
	return catalog(options, args, wingetManifests)
}

func runVerify(options *flag.FlagSet, args []string) error {
	dist := options.String("dist", "dist", "directory with the release files")
	signers := options.String("allowed-signers", "", "OpenSSH allowed_signers file with trusted release keys")
	if err := parse(options, args); err != nil {
		return err
	}
	return describe(*dist, *signers)
}

func runSign(options *flag.FlagSet, args []string) error {
	dist := options.String("dist", "dist", "directory with the release files")
	key := options.String("key", "", "OpenSSH private key, or a public key held by ssh-agent")
	if err := parse(options, args); err != nil {
		return err
	}
	if *key == "" {
		return errors.New("sign needs -key")
	}
	if err := release.Sign(*dist, *key); err != nil {
		return err
	}
	fmt.Println("Signed. Check it with: verify -allowed-signers FILE")
	return nil
}

// describe checks everything and prints one line for a log.
func describe(dir, signers string) error {
	r, err := release.Open(dir, signers)
	if err != nil {
		return err
	}
	if err := r.Verify(); err != nil {
		return err
	}
	if err := r.Complete(); err != nil {
		return err
	}
	fmt.Printf("nuntius %s, commit %s, %s, %d files match %s\n", r.Version, r.Commit, r.GoVersion, len(r.Sums), release.SumsFile)
	if r.Modified {
		fmt.Println("MODIFIED: built from a tree with uncommitted changes")
	}
	if r.Key == "" {
		fmt.Println("UNSIGNED: the checksums detect damage, not a replaced release")
	} else {
		fmt.Println("SIGNED by trusted key", r.Key)
	}
	return nil
}
