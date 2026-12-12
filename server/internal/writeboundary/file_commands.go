package writeboundary

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
)

func (c *shellCheck) fileCommand(command string, args []shellWord, state *shellState) {
	if command == "sed" {
		c.sed(args, state)
		return
	}
	short, valuedShort, long, valuedLong := fileCommandOptions(command)
	paths, ok := fileOperandsWithArgs(args, short, valuedShort, long, valuedLong)
	if !ok {
		c.refuse("unverified shell file command", command)
		return
	}
	switch command {
	case "mv", "cp":
		c.transfer(command, args, paths, state)
	default:
		for _, path := range paths {
			c.writeTarget(state, path, command == "mkdir", command == "tee")
		}
	}
}

func fileCommandOptions(command string) (short, valuedShort string, long, valuedLong []string) {
	switch command {
	case "tee":
		return "ai", "", []string{"--append", "--ignore-interrupts"}, nil
	case "touch":
		return "amc", "dt", []string{"--no-create"}, []string{"--date"}
	case "mkdir":
		return "pv", "m", []string{"--parents", "--verbose"}, []string{"--mode"}
	case "rm":
		return "fdiIrRv", "", []string{"--force", "--recursive", "--interactive", "--verbose", "--one-file-system", "--preserve-root"}, nil
	case "rmdir":
		return "v", "", []string{"--verbose", "--ignore-fail-on-non-empty"}, nil
	case "cp":
		return "aPfinprRv", "", []string{"--archive", "--force", "--interactive", "--no-clobber", "--recursive", "--verbose"}, nil
	case "mv":
		return "finv", "", []string{"--force", "--interactive", "--no-clobber", "--verbose"}, nil
	default:
		return "", "", nil, nil
	}
}

// fileOperandsWithShortArgs additionally accepts valued short options in valuedShort
// (either attached, e.g. -k2,2n / -t: / -L2, or consuming the next argument).
func fileOperandsWithShortArgs(args []shellWord, short, valuedShort string, long []string) ([]shellWord, bool) {
	return fileOperandsWithArgs(args, short, valuedShort, long, nil)
}

// fileOperandsWithArgs additionally accepts valued long options in valuedLong
// (either inline, e.g. --key=2,2, or consuming the next argument).
func fileOperandsWithArgs(args []shellWord, short, valuedShort string, long, valuedLong []string) ([]shellWord, bool) {
	var paths []shellWord
	options := true
	for i := 0; i < len(args); i++ {
		word := args[i]
		if word.dynamic {
			return nil, false
		}
		if options && strings.HasPrefix(word.text, "-") && word.text != "-" {
			if word.text == "--" {
				options = false
			} else if strings.HasPrefix(word.text, "--") {
				flag, val, inline := strings.Cut(word.text, "=")
				if !inline && slices.Contains(long, flag) {
					continue
				}
				if slices.Contains(valuedLong, flag) {
					if inline {
						if val == "" {
							return nil, false
						}
						continue
					}
					if i+1 >= len(args) || args[i+1].dynamic {
						return nil, false
					}
					i++
					continue
				}
				return nil, false
			} else {
				flags := word.text[1:]
				for j := 0; j < len(flags); j++ {
					ch := flags[j]
					if strings.IndexByte(short, ch) >= 0 {
						continue
					}
					if strings.IndexByte(valuedShort, ch) >= 0 {
						if j+1 == len(flags) {
							if i+1 >= len(args) || args[i+1].dynamic {
								return nil, false
							}
							i++
						}
						break
					}
					return nil, false
				}
			}
		} else {
			paths = append(paths, word)
		}
	}
	return paths, true
}

func cpRecursive(args []shellWord) bool {
	for _, arg := range args {
		if arg.text == "--" {
			break
		}
		if arg.text == "--recursive" || arg.text == "--archive" {
			return true
		}
		if strings.HasPrefix(arg.text, "-") && !strings.HasPrefix(arg.text, "--") && strings.ContainsAny(arg.text[1:], "rRa") {
			return true
		}
	}
	return false
}

func (c *shellCheck) existingTreeSafe(root string) bool {
	info, err := os.Lstat(root)
	if err != nil {
		return os.IsNotExist(err)
	}
	if !info.IsDir() {
		return true
	}
	const maxEntries = 1024
	count := 0
	safe := true
	err = filepath.WalkDir(root, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			safe = false
			return filepath.SkipAll
		}
		count++
		if count > maxEntries {
			safe = false
			return filepath.SkipAll
		}
		if d.Type()&os.ModeSymlink != 0 {
			if _, ok := c.writablePath(filepath.Dir(p), p, false); !ok {
				safe = false
				return filepath.SkipAll
			}
			return nil
		}
		if !d.IsDir() {
			info, infoErr := d.Info()
			if infoErr != nil || !info.Mode().IsRegular() || !singleFileLink(info) {
				safe = false
				return filepath.SkipAll
			}
		}
		return nil
	})
	return err == nil && safe
}

func (c *shellCheck) transfer(command string, args, paths []shellWord, state *shellState) {
	if len(paths) < 2 {
		c.refuse("unverified shell file command", command)
		return
	}
	recursive := command == "cp" && cpRecursive(args)
	target := paths[len(paths)-1]
	for _, cwd := range state.cwds {
		dir, ok := c.writablePath(cwd, target.text, true)
		if !ok {
			c.refuse("shell write outside writable roots", target.text)
			return
		}
		info, err := os.Stat(dir)
		isDir := err == nil && info.IsDir()
		for _, source := range paths[:len(paths)-1] {
			if command == "mv" {
				c.writeTarget(state, source, false, false)
			}
			if isDir {
				if recursive && len(source.text) > 0 && os.IsPathSeparator(source.text[len(source.text)-1]) && !c.existingTreeSafe(dir) {
					c.refuse("shell write outside writable roots", target.text)
					return
				}
				dest := dir + string(filepath.Separator) + filepath.Base(source.text)
				resolved, ok := c.writablePath(cwd, dest, false)
				if !ok || (recursive && !c.existingTreeSafe(resolved)) {
					c.refuse("shell write outside writable roots", dest)
					return
				}
			} else {
				resolved, ok := c.writablePath(cwd, target.text, false)
				if !ok || (recursive && !c.existingTreeSafe(resolved)) {
					c.refuse("shell write outside writable roots", target.text)
					return
				}
			}
		}
	}
}

// Restrict scripts to printing, deleting or quitting on addressed lines, and substitution using a common
// delimiter (/|#@:,) without e/w flags. Sed's read/write/execute language is distinct from the outer shell AST.
var sedAddressPrefix = lazyre.New(`^(?:[0-9$]+(?:,[0-9$]+)?[ \t]*)`)

func isInertSedScript(script string) bool {
	if strings.ContainsAny(script, "\r\n") {
		return false
	}
	s := script
	if loc := sedAddressPrefix.FindStringIndex(s); loc != nil {
		s = s[loc[1]:]
	}
	if s == "p" || s == "q" || s == "d" {
		return true
	}
	if len(s) < 4 || s[0] != 's' {
		return false
	}
	delim := s[1]
	if strings.IndexByte("/|#@:,", delim) < 0 {
		return false
	}
	i := 2
	for range 2 {
		closed := false
		for i < len(s) {
			if s[i] == '\\' {
				if i+1 >= len(s) {
					return false
				}
				i += 2
				continue
			}
			if s[i] == delim {
				i++
				closed = true
				break
			}
			i++
		}
		if !closed {
			return false
		}
	}
	for ; i < len(s); i++ {
		c := s[i]
		if c != 'g' && c != 'i' && c != 'I' && c != 'm' && c != 'M' && c != 'p' && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

func (c *shellCheck) sed(args []shellWord, state *shellState) {
	var scripts, paths []shellWord
	inPlace, options := false, true
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg.dynamic {
			c.refuse("unverified sed arguments", "sed")
			return
		}
		if options {
			switch {
			case arg.text == "--":
				options = false
				continue
			case arg.text == "--quiet" || arg.text == "--silent" || arg.text == "--regexp-extended" || arg.text == "--unbuffered":
				continue
			case arg.text == "-e" || arg.text == "--expression":
				i++
				if i >= len(args) {
					c.refuse("unverified sed arguments", "sed "+arg.text)
					return
				}
				scripts = append(scripts, args[i])
				continue
			case strings.HasPrefix(arg.text, "--expression="):
				scripts = append(scripts, shellWord{text: strings.TrimPrefix(arg.text, "--expression=")})
				continue
			case arg.text == "--in-place" || strings.HasPrefix(arg.text, "--in-place="):
				inPlace = true
				if arg.text != "--in-place" && arg.text != "--in-place=" {
					c.refuse("unverified sed backup path", "sed "+arg.text)
					return
				}
				continue
			case strings.HasPrefix(arg.text, "--"):
				c.refuse("unverified sed arguments", "sed "+arg.text)
				return
			case strings.HasPrefix(arg.text, "-") && len(arg.text) > 1:
				flags := arg.text[1:]
				for j := 0; j < len(flags); j++ {
					switch flags[j] {
					case 'n', 'E', 'r', 'u':
					case 'i':
						inPlace = true
						if j+1 < len(flags) {
							c.refuse("unverified sed backup path", "sed "+arg.text)
							return
						}
						// BSD sed may take a separate empty backup suffix. Only the empty suffix has no second write path.
						if i+1 < len(args) && args[i+1].text == "" && !args[i+1].dynamic {
							i++
						}
					case 'e':
						if j+1 < len(flags) {
							scripts = append(scripts, shellWord{text: flags[j+1:]})
						} else {
							i++
							if i >= len(args) {
								c.refuse("unverified sed arguments", "sed "+arg.text)
								return
							}
							scripts = append(scripts, args[i])
						}
						j = len(flags)
					default:
						c.refuse("unverified sed arguments", "sed "+arg.text)
						return
					}
				}
				continue
			}
		}
		if len(scripts) == 0 {
			scripts = append(scripts, arg)
			options = false
		} else {
			paths = append(paths, arg)
		}
	}
	if len(scripts) == 0 || slices.ContainsFunc(scripts, func(script shellWord) bool {
		return script.dynamic || !isInertSedScript(script.text)
	}) {
		c.refuse("unverified sed script", "sed")
		return
	}
	if inPlace {
		for _, target := range paths {
			c.writeTarget(state, target, false, false)
		}
	}
}
