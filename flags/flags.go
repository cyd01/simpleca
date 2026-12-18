package flags

import (
	"bufio"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jlaffaye/ftp"
	"github.com/pelletier/go-toml/v2"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"gopkg.in/yaml.v3"
)

func formatname(name string) string {
	return strings.ReplaceAll(name, "_", "-")
}

type INFOS struct {
	Aliases  []string
	Hidden   bool
	Required bool
	Vars     []string
	InitFunc func(key string, val interface{})
}

type Flags struct {
	flagName        string
	flagConfigFiles []string
	flagSet         *flag.FlagSet
	flagInfos       map[string]INFOS
}

func fail(pattern string, opts ...interface{}) {
	debug("panic: "+pattern+"\n", opts...)
	//panic(fmt.Sprintf("panic: "+pattern+"\n", opts...))
	os.Exit(1)
}

func debug(pattern string, opts ...interface{}) {
	fmt.Fprintf(os.Stderr, pattern, opts...)
}

func NewFlag(opts ...interface{}) *Flags {
	name := ""
	for index, val := range opts {
		switch index {
		case 0:
			switch val := val.(type) {
			case string:
				name = val
				break
			default:
				fail("failed to get flag name, not a string")
			}
		}
	}
	f := &Flags{
		flagName:        name,
		flagConfigFiles: []string{},
		flagSet:         flag.NewFlagSet(name, flag.ContinueOnError),
		flagInfos:       make(map[string]INFOS, 0),
	}
	f.SetUsage(f.defaultUsage)
	f.SetDefaultConfigFiles()
	return f
}

func (f *Flags) NameFromAlias(alias string) string {
	for key, val := range f.flagInfos {
		if slices.Contains(val.Aliases, alias) {
			return key
		}
	}
	return ""
}

func (f *Flags) Aliases(name string) []string {
	for key, val := range f.flagInfos {
		if key == name {
			return val.Aliases
		}
	}
	return []string{}
}

func (f *Flags) forgevar(name string) []string {
	if infos, ok := f.flagInfos[name]; ok {
		if len(infos.Vars) > 0 {
			return infos.Vars
		}
	}
	if len(f.flagName) == 0 {
		return []string{strings.ReplaceAll(strings.ReplaceAll(strings.ToUpper(name), "-", "_"), ".", "_")}
	} else if f.flagName == "-" {
		return []string{}
	} else if len(f.flagName) > 0 {
		return []string{strings.ReplaceAll(strings.ReplaceAll(strings.ToUpper(f.flagName+"_"+name), "-", "_"), ".", "_")}
	}
	return []string{}
}

/* Manage optional parameters */
func (f *Flags) Hidden(name string) {
	if entry, found := f.flagInfos[name]; found {
		entry.Hidden = true
		f.flagInfos[name] = entry
	} else {
		f.flagInfos[name] = INFOS{Hidden: true}
	}
}

func (f *Flags) Required(name string) {
	if entry, found := f.flagInfos[name]; found {
		entry.Required = true
		f.flagInfos[name] = entry
	} else {
		f.flagInfos[name] = INFOS{Required: true}
	}
}

func (f *Flags) Vars(name string, vars []string) {
	if entry, found := f.flagInfos[name]; found {
		entry.Vars = vars
		f.flagInfos[name] = entry
	} else {
		f.flagInfos[name] = INFOS{Vars: vars}
	}
}

func (f *Flags) InitFunc(name string, fct func(key string, val interface{})) {
	if entry, found := f.flagInfos[name]; found {
		entry.InitFunc = fct
		f.flagInfos[name] = entry
	} else {
		f.flagInfos[name] = INFOS{Hidden: false, InitFunc: fct}
	}
}

type FlagsOptionFunc func(f *Flags, param string) error

func WithAlias(a ...interface{}) FlagsOptionFunc {
	nv := []string{}
	if len(a) > 0 {
		for _, v := range a {
			switch v := v.(type) {
			case []string:
				nv = append(nv, v...)
			case string:
				nv = append(nv, v)
			}
		}
	}
	nv = removeDuplicateStr(nv)
	return func(f *Flags, param string) error {
		for _, alias := range nv {
			if len(alias) >= 1 {
				f.addAlias(formatname(param), alias)
			}
		}
		return nil
	}
}

func WithHidden() FlagsOptionFunc {
	return func(f *Flags, param string) error {
		f.Hidden(param)
		return nil
	}
}

func WithRequired() FlagsOptionFunc {
	return func(f *Flags, param string) error {
		f.Required(param)
		return nil
	}
}

func WithVars(vars ...interface{}) FlagsOptionFunc {
	nv := []string{}
	if len(vars) > 0 {
		for _, vv := range vars {
			switch vars := vv.(type) {
			case []string:
				nv = append(nv, vars...)
			case string:
				nv = append(nv, vars)
			}
		}
	}
	return func(f *Flags, param string) error {
		v := []string{}
		if infos, ok := f.flagInfos[param]; ok {
			v = infos.Vars
		}
		v = append(v, nv...)
		f.Vars(param, removeDuplicateStr(v))
		return nil
	}
}

type FlagsInitFunc func(key string, val interface{})

func WithInitFunc(ff FlagsInitFunc) FlagsOptionFunc {
	return func(f *Flags, param string) error {
		f.InitFunc(param, ff)
		return nil
	}
}

func (f *Flags) manageOptionalParameters(name string, opts ...interface{}) {
	for index, val := range opts {
		switch index {
		case 0: //the first optional: Hidden (bool)
			if hidden, ok := val.(bool); ok && hidden {
				f.Hidden(name)
			} else if ff, ok := val.(FlagsOptionFunc); ok {
				ff(f, name)
			}
		case 1: //the second optional: Required (bool)
			if required, ok := val.(bool); ok && required {
				f.Required(name)
			} else if ff, ok := val.(FlagsOptionFunc); ok {
				ff(f, name)
			}
		case 2: // The third optional: InitFunc (InitFunc)
			if ff, ok := val.(FlagsInitFunc); ok {
				f.InitFunc(name, ff)
			} else if ff, ok := val.(FlagsOptionFunc); ok {
				ff(f, name)
			}
		default: // default (for With... function)
			if ff, ok := val.(FlagsOptionFunc); ok {
				ff(f, name)
			}
		}
	}
}

/* follow functions from official 'flag' package */
func (f *Flags) Arg(i int) string {
	return f.flagSet.Arg(i)
}

func (f *Flags) Args() []string {
	return f.flagSet.Args()
}

func (f *Flags) NArg() int {
	return f.flagSet.NArg()
}

func (f *Flags) NFlag() int {
	return f.flagSet.NFlag()
}

func (f *Flags) Name() string {
	return f.flagSet.Name()
}

func (f *Flags) Parsed() bool {
	return f.flagSet.Parsed()
}

func (f *Flags) Set(name, value string) error {
	return f.flagSet.Set(name, value)
}

/* add configuration files */
func (f *Flags) AddConfigFile(filename string) bool {
	if !existsfile(filename) {
		return false
	}
	f.flagConfigFiles = append(f.flagConfigFiles, filename)
	return true
}

func (f *Flags) SetConfigFile(filename string) bool {
	if (filename == "-") || (filename == "") {
		f.flagConfigFiles = []string{}
		return true
	}
	if !existsfile(filename) {
		return false
	}
	f.flagConfigFiles = []string{filename}
	return true
}

func (f *Flags) SetDefaultConfigFiles() bool {
	found := false
	if len(f.flagName) > 0 {
		for _, filename := range []string{
			os.Getenv("HOME") + "/." + f.flagName + "/config.conf",
			os.Getenv("HOME") + "/." + f.flagName + "/config.json",
			os.Getenv("HOME") + "/." + f.flagName + "/config.yaml",
			os.Getenv("HOME") + "/." + f.flagName + "rc",
			"./" + f.flagName + "rc"} {
			if existsfile(filename) {
				f.AddConfigFile(filename)
				found = true
			}
		}
	}
	return found
}

/* usage managment */
func (f *Flags) SetUsage(fn func()) {
	f.flagSet.Usage = fn
}

func (f *Flags) Usage() {
	f.flagSet.Usage()
}

func (f *Flags) defaultUsage() {
	if f.flagName == "" {
		fmt.Fprintf(f.flagSet.Output(), "Usage:\n")
	} else {
		fmt.Fprintf(f.flagSet.Output(), "Usage of %s:\n", f.flagName)
	}
	f.PrintDefaults()
	os.Exit(0)
}

/* parse arguments */
func (f *Flags) Parse() error {
	return f.ParseArgs(os.Args[1:])
}

func (f *Flags) ParseArgs(arguments []string) error {
	args := arguments
	if len(args) > 0 {
		for i := 0; i < len(args); i++ { // we replace alias by long name
			if args[i] == "--" {
				break
			}
			if strings.HasPrefix(args[i], "-") && (args[i] != "-") {
				var v string
				if strings.HasPrefix(args[i], "--") {
					v = args[i][2:]
				} else {
					v = args[i][1:]
				}
				n := f.NameFromAlias(v)
				if len(n) > 0 {
					args[i] = "-" + n
					v = n
				}
			}
		}
	}

	var requiredFlags, receivedFlags []string
	f.flagSet.VisitAll(func(fl *flag.Flag) { // we list required flags
		if f.flagInfos[fl.Name].Required {
			requiredFlags = append(requiredFlags, fl.Name)
		}
	})

	err := f.flagSet.Parse(args) // we evaluate flags

	if len(args) > 0 {
		for i := 0; i < len(args); i++ {
			if args[i] == "--" {
				break
			}
			if strings.HasPrefix(args[i], "-") && (args[i] != "-") {
				var v string
				if strings.HasPrefix(args[i], "--") {
					v = args[i][2:]
				} else {
					v = args[i][1:]
				}
				receivedFlags = append(receivedFlags, v)   // we list received flags
				if infos, found := f.flagInfos[v]; found { // is flag has additional infos
					if infos.InitFunc != nil { // we execute init function if exists for flag
						fl := f.flagSet.Lookup(v)
						//fmt.Printf("%v %v\n", v, (*fl).Value)
						infos.InitFunc(v, interface{}((*fl).Value))
					}
				}
			}
		}
	}

	//we test if we have received all required flags
	for _, v := range requiredFlags {
		if !slices.Contains(receivedFlags, v) {
			fmt.Fprintf(os.Stderr, "missing required flag: %s\n", v)
			os.Exit(1)
		}
	}
	return err
}

/* alias (short name) */
func (f *Flags) existFlagOrAlias(name string) bool {
	if len(name) > 0 {
		if _, ok := f.flagInfos[name]; ok {
			return true
		}
		if len(f.NameFromAlias(name)) > 0 {
			return true
		}
	}
	return false
}
func (f *Flags) failIfExistFlagOrAlias(name string) {
	if f.existFlagOrAlias(name) {
		if len(f.flagName) > 0 {
			fail("flag redefined: '" + name + "' for command '" + f.flagName + "'")
		} else {
			fail("flag redefined: '" + name + "'")
		}
	}
}

func (f *Flags) addAlias(longName, shortName string) {
	if longName == shortName {
		return
	}
	f.failIfExistFlagOrAlias(shortName)
	if entry, found := f.flagInfos[longName]; found {
		entry.Aliases = append(entry.Aliases, shortName)
		sort.Strings(entry.Aliases)
		f.flagInfos[longName] = entry
	} else {
		f.flagInfos[longName] = INFOS{Aliases: []string{shortName}, Hidden: false}
	}
}

// -- string Value
type stringValue string

/*
	func newStringValue(val string, p *string) *stringValue {
		*p = val
		return (*stringValue)(p)
	}
*/
func (s *stringValue) Set(val string) error {
	*s = stringValue(val)
	return nil
}

func (s *stringValue) Get() interface{} { return string(*s) }

func (s *stringValue) String() string { return string(*s) }

/* stringSliceValue definition */
type stringSliceValue struct {
	value   *[]string
	changed bool
}

func (s *stringSliceValue) Set(val string) error {
	if !s.changed {
		*s.value = nil
		s.changed = true
	}
	*s.value = append(*s.value, val)
	return nil
}

func (s *stringSliceValue) Get() interface{} {
	if s.value == nil {
		return []string(nil)
	}
	return slices.Clone(*s.value)
}

func (s *stringSliceValue) String() string {
	if s.value == nil {
		return "[]"
	}
	return fmt.Sprint(*s.value)
}

/* intSliceValue definition */
type intSliceValue struct {
	value   *[]int
	changed bool
}

func (s *intSliceValue) Set(val string) error {
	n, err := strconv.Atoi(val)
	if err != nil {
		return err
	}
	if !s.changed {
		*s.value = nil
		s.changed = true
	}
	*s.value = append(*s.value, n)
	return nil
}

func (s *intSliceValue) Get() interface{} {
	if s.value == nil {
		return []int(nil)
	}
	return slices.Clone(*s.value)
}

func (s *intSliceValue) String() string {
	if s.value == nil {
		return "[]"
	}
	return fmt.Sprint(*s.value)
}

/* float64SliceValue definition */
type float64SliceValue struct {
	value   *[]float64
	changed bool
}

func (s *float64SliceValue) Set(val string) error {
	n, err := strconv.ParseFloat(val, 64)
	if err != nil {
		return err
	}
	if !s.changed {
		*s.value = nil
		s.changed = true
	}
	*s.value = append(*s.value, n)
	return nil
}

func (s *float64SliceValue) Get() interface{} {
	if s.value == nil {
		return []float64(nil)
	}
	return slices.Clone(*s.value)
}

func (s *float64SliceValue) String() string {
	if s.value == nil {
		return "[]"
	}
	return fmt.Sprint(*s.value)
}

func isZeroValue(fl *flag.Flag, value string) bool {
	// Build a zero value of the flag's Value type, and see if the
	// result of calling its String method equals the value passed in.
	// This works unless the Value type is itself an interface type.
	typ := reflect.TypeOf(fl.Value)
	var z reflect.Value
	if typ.Kind() == reflect.Ptr {
		z = reflect.New(typ.Elem())
	} else {
		z = reflect.Zero(typ)
	}
	return value == z.Interface().(flag.Value).String()
}

func (f *Flags) PrintDefaults() {
	f.flagSet.VisitAll(func(fl *flag.Flag) {
		if f.flagInfos[fl.Name].Hidden {
			if (len(os.Getenv("DEBUG")) == 0) || (os.Getenv("DEBUG") == "0") || (os.Getenv("DEBUG") == "false") {
				return
			}
		}
		var b strings.Builder
		fmt.Fprintf(&b, "  -%s", fl.Name) // Two spaces before -; see next two comments.
		if v := f.Aliases(fl.Name); len(v) > 0 {
			for _, a := range v {
				fmt.Fprintf(&b, ", -%s", a)
			}
		}
		name, usage := flag.UnquoteUsage(fl)
		if len(name) > 0 {
			b.WriteString(" ")
			b.WriteString(name)
		}
		if f.flagInfos[fl.Name].Required {
			fmt.Fprintf(&b, " *")
		}
		if _, ok := fl.Value.(*stringSliceValue); ok {
			fmt.Fprint(&b, " [R]")
		} else if _, ok := fl.Value.(*intSliceValue); ok {
			fmt.Fprint(&b, " [R]")
		} else if _, ok := fl.Value.(*float64SliceValue); ok {
			fmt.Fprint(&b, " [R]")
		}

		// Boolean flags of one ASCII letter are so common we
		// treat them specially, putting their usage on the same line.
		if b.Len() <= 4 { // space, space, '-', 'x'.
			b.WriteString("\t")
		} else {
			// Four spaces before the tab triggers good alignment
			// for both 4- and 8-space tab stops.
			b.WriteString("\n    \t")
		}
		b.WriteString(strings.ReplaceAll(usage, "\n", "\n    \t"))

		if !isZeroValue(fl, fl.DefValue) {
			if _, ok := fl.Value.(*stringValue); ok {
				// put quotes on the value
				fmt.Fprintf(&b, " (default %q)", fl.DefValue)
			} else {
				fmt.Fprintf(&b, " (default %v)", strings.ReplaceAll(fl.DefValue, "\n", "\\n"))
			}
		}
		if len(f.flagInfos[fl.Name].Vars) > 0 {
			list := "["
			for i, v := range f.flagInfos[fl.Name].Vars {
				if i > 0 {
					list += " "
				}
				list = list + "$" + v
			}
			list += "]"
			fmt.Fprintf(&b, " %s", list)
		}
		fmt.Fprint(f.flagSet.Output(), b.String(), "\n")
	})
}

/* load data from toml, json, yaml files into a structure */
func loadData(content []byte) (map[string]interface{}, error) {
	data := make(map[string]interface{})
	if err := toml.Unmarshal(content, &data); err != nil {
		if err := json.Unmarshal(content, &data); err != nil {
			if err := yaml.Unmarshal(content, &data); err != nil {
				return data, errors.New("can not read data")
			}
		}
	}
	return data, nil
}

/*
 * Bool
 */
func (f *Flags) BoolP(longName, shortName string, value bool, usage string, opts ...interface{}) *bool {
	p := new(bool)
	f.BoolVarP(p, longName, shortName, value, usage, opts...)
	return p
}
func (f *Flags) Bool(name string, value bool, usage string, opts ...interface{}) *bool {
	p := new(bool)
	f.BoolVar(p, name, value, usage, opts...)
	return p
}
func (f *Flags) BoolVar(vr *bool, name string, value bool, usage string, opts ...interface{}) {
	f.BoolVarP(vr, name, "", value, usage, opts...)
}
func (f *Flags) BoolVarP(vr *bool, longName, shortName string, value bool, usage string, opts ...interface{}) {
	f.failIfExistFlagOrAlias(longName)
	if len(shortName) >= 1 {
		f.failIfExistFlagOrAlias(shortName)
		f.addAlias(formatname(longName), shortName)
	}
	f.manageOptionalParameters(longName, opts...)
	val := value
	if v, err := f.getConfigBool(longName); err == nil {
		val = v
	}
	l := f.forgevar(longName)
	for _, n := range l {
		if v, b := os.LookupEnv(n); b {
			if strings.EqualFold(v, "1") || strings.EqualFold(v, "true") {
				val = true
			} else {
				val = false
			}
			break
		}
	}
	f.flagSet.BoolVar(vr, formatname(longName), val, usage)
}

/* search property in configurations files */
func (f *Flags) getConfigBool(name string) (bool, error) {
	val := bool(false)
	found := false
	for _, filename := range f.flagConfigFiles {
		if (len(filename) > 0) && existsfile(filename) {
			/* load configuration file */
			var content []byte
			var err error = nil
			if content, err = os.ReadFile(filename); err == nil {
				/* parse configuration file */
				data, err := loadData(content)
				if err == nil {
					/* search fo name property */
					for k, v := range data {
						if k == name {
							if vv, ok := v.(bool); ok {
								val = vv
								found = true
							}
						}
					}
				}
			}
		}
	}
	if found {
		return val, nil
	} else {
		return val, errors.New("property not found")
	}
}

/*
 * Duration
 */
func (f *Flags) DurationP(longName, shortName string, value time.Duration, usage string, opts ...interface{}) *time.Duration {
	p := new(time.Duration)
	f.DurationVarP(p, longName, shortName, value, usage, opts...)
	return p
}
func (f *Flags) Duration(name string, value time.Duration, usage string, opts ...interface{}) *time.Duration {
	p := new(time.Duration)
	f.DurationVar(p, name, value, usage, opts...)
	return p
}
func (f *Flags) DurationVar(vr *time.Duration, name string, value time.Duration, usage string, opts ...interface{}) {
	f.DurationVarP(vr, name, "", value, usage, opts...)
}
func (f *Flags) DurationVarP(vr *time.Duration, longName, shortName string, value time.Duration, usage string, opts ...interface{}) {
	f.failIfExistFlagOrAlias(longName)
	if len(shortName) >= 1 {
		f.failIfExistFlagOrAlias(shortName)
		f.addAlias(formatname(longName), shortName)
	}
	f.manageOptionalParameters(longName, opts...)
	val := value
	if v, err := f.getConfigDuration(longName); err == nil {
		val = v
	}
	l := f.forgevar(longName)
	for _, n := range l {
		if v, b := os.LookupEnv(n); b {
			if vv, err := time.ParseDuration(v); err == nil {
				val = vv
			}
			break
		}
	}
	f.flagSet.DurationVar(vr, formatname(longName), val, usage)
}

/* search property in configurations files */
func (f *Flags) getConfigDuration(name string) (time.Duration, error) {
	val := time.Duration(0)
	found := false
	for _, filename := range f.flagConfigFiles {
		if (len(filename) > 0) && existsfile(filename) {
			/* load configuration file */
			var content []byte
			var err error = nil
			if content, err = os.ReadFile(filename); err == nil {
				/* parse configuration file */
				data, err := loadData(content)
				if err == nil {
					/* search fo name property */
					for k, v := range data {
						if k == name {
							if vv, ok := v.(time.Duration); ok {
								val = vv
								found = true
							}
						}
					}
				}
			}
		}
	}
	if found {
		return val, nil
	} else {
		return val, errors.New("property not found")
	}
}

/*
 * File
 */
func (f *Flags) FileP(longName, shortName string, value string, usage string, opts ...interface{}) *[]byte {
	p := new([]byte)
	f.FileVarP(p, longName, shortName, value, usage, opts...)
	return p
}
func (f *Flags) File(name string, value string, usage string, opts ...interface{}) *[]byte {
	p := new([]byte)
	f.FileVar(p, name, value, usage, opts...)
	return p
}
func (f *Flags) FileVar(vr *[]byte, name string, value string, usage string, opts ...interface{}) {
	f.FileVarP(vr, name, "", value, usage, opts...)
}
func (f *Flags) FileVarP(vr *[]byte, longName, shortName string, value string, usage string, opts ...interface{}) {
	f.failIfExistFlagOrAlias(longName)
	if len(shortName) >= 1 {
		f.failIfExistFlagOrAlias(shortName)
		f.addAlias(formatname(longName), shortName)
	}

	f.manageOptionalParameters(longName, opts...)

	val := value
	if v, err := f.getConfigFile(longName); err == nil {
		val = v
	}
	l := f.forgevar(longName)
	for _, n := range l {
		if v, b := os.LookupEnv(n); b {
			val = v
			break
		}
	}
	f.manageOptionalParameters(longName, WithInitFunc(func(key string, v interface{}) { // transform default flag.String with flags.File ([]byte)
		if b, ok := v.([]byte); ok {
			*vr = b
		} else if s, ok := v.(string); ok {
			content, err := load(s)
			if err == nil {
				*vr = content
			}
		} else if filename, ok := v.(flag.Value); ok {
			content, err := load(filename.String())
			if err == nil {
				*vr = content
			}
		}
		/*
			if filename, ok := v.(flag.Value); ok {
				content, err := load(filename.String())
				if err == nil {
					*vr = content
				}
			} else if b, ok := v.([]byte); ok {
				*vr = b
			}
		*/
	}))
	v := val
	f.flagSet.StringVar(&v, formatname(longName), val, usage)
}

/* search property in configurations files */
func (f *Flags) getConfigFile(name string) (string, error) {
	val := ""
	found := false
	for _, filename := range f.flagConfigFiles {
		if (len(filename) > 0) && existsfile(filename) {
			/* load configuration file */
			var content []byte
			var err error = nil
			if content, err = os.ReadFile(filename); err == nil {
				/* parse configuration file */
				data, err := loadData(content)
				if err == nil {
					/* search fo name property */
					for k, v := range data {
						if k == name {
							if vv, ok := v.(string); ok {
								val = vv
								found = true
							}
						}
					}
				}
			}
		}
	}
	if found {
		return val, nil
	} else {
		return val, errors.New("property not found")
	}
}

/*
 * Func
 */
func (f *Flags) FuncP(longName, shortName string, usage string, fn func(string) error) {
	f.failIfExistFlagOrAlias(longName)
	if len(shortName) >= 1 {
		f.failIfExistFlagOrAlias(shortName)
		f.addAlias(formatname(longName), shortName)
	}
	f.flagSet.Func(formatname(longName), usage, fn)
}
func (f *Flags) Func(name string, usage string, fn func(string) error) {
	f.FuncP(name, "", usage, fn)
}

/*
 * Int
 */
func (f *Flags) IntP(longName, shortName string, value int, usage string, opts ...interface{}) *int {
	p := new(int)
	f.IntVarP(p, longName, shortName, value, usage, opts...)
	return p
}
func (f *Flags) Int(name string, value int, usage string, opts ...interface{}) *int {
	p := new(int)
	f.IntVar(p, name, value, usage, opts...)
	return p
}
func (f *Flags) IntVar(vr *int, name string, value int, usage string, opts ...interface{}) {
	f.IntVarP(vr, name, "", value, usage, opts...)
}
func (f *Flags) IntVarP(vr *int, longName, shortName string, value int, usage string, opts ...interface{}) {
	f.failIfExistFlagOrAlias(longName)
	if len(shortName) >= 1 {
		f.failIfExistFlagOrAlias(shortName)
		f.addAlias(formatname(longName), shortName)
	}
	f.manageOptionalParameters(longName, opts...)
	val := value
	if v, err := f.getConfigInt(longName); err == nil {
		val = v
	}
	l := f.forgevar(longName)
	for _, n := range l {
		if v, b := os.LookupEnv(n); b {
			if vv, err := strconv.Atoi(v); err == nil {
				val = vv
			}
			break
		}
	}
	f.flagSet.IntVar(vr, formatname(longName), val, usage)
}

/* search property in configurations files */
func (f *Flags) getConfigInt(name string) (int, error) {
	val := int(0)
	found := false
	for _, filename := range f.flagConfigFiles {
		if (len(filename) > 0) && existsfile(filename) {
			/* load configuration file */
			var content []byte
			var err error = nil
			if content, err = os.ReadFile(filename); err == nil {
				/* parse configuration file */
				data, err := loadData(content)
				if err == nil {
					/* search fo name property */
					for k, v := range data {
						if k == name {
							if vv, ok := v.(int); ok {
								val = vv
								found = true
							}
						}
					}
				}
			}
		}
	}
	if found {
		return val, nil
	} else {
		return val, errors.New("property not found")
	}
}

/*
 * Float64
 */
func (f *Flags) Float64P(longName, shortName string, value float64, usage string, opts ...interface{}) *float64 {
	p := new(float64)
	f.Float64VarP(p, longName, shortName, value, usage, opts...)
	return p
}
func (f *Flags) Float64(name string, value float64, usage string, opts ...interface{}) *float64 {
	p := new(float64)
	f.Float64Var(p, name, value, usage, opts...)
	return p
}
func (f *Flags) Float64Var(vr *float64, name string, value float64, usage string, opts ...interface{}) {
	f.Float64VarP(vr, name, "", value, usage, opts...)
}
func (f *Flags) Float64VarP(vr *float64, longName, shortName string, value float64, usage string, opts ...interface{}) {
	f.failIfExistFlagOrAlias(longName)
	if len(shortName) >= 1 {
		f.failIfExistFlagOrAlias(shortName)
		f.addAlias(formatname(longName), shortName)
	}
	f.manageOptionalParameters(longName, opts...)
	val := value
	if v, err := f.getConfigFloat64(longName); err == nil {
		val = v
	}
	l := f.forgevar(longName)
	for _, n := range l {
		if v, b := os.LookupEnv(n); b {
			if vv, err := strconv.ParseFloat(v, 64); err == nil {
				val = vv
			}
			break
		}
	}
	f.flagSet.Float64Var(vr, formatname(longName), val, usage)
}

/* search property in configurations files */
func (f *Flags) getConfigFloat64(name string) (float64, error) {
	val := float64(0)
	found := false
	for _, filename := range f.flagConfigFiles {
		if (len(filename) > 0) && existsfile(filename) {
			/* load configuration file */
			var content []byte
			var err error = nil
			if content, err = os.ReadFile(filename); err == nil {
				/* parse configuration file */
				data, err := loadData(content)
				if err == nil {
					/* search fo name property */
					for k, v := range data {
						if k == name {
							if vv, ok := v.(float64); ok {
								val = vv
								found = true
							}
						}
					}
				}
			}
		}
	}
	if found {
		return val, nil
	} else {
		return val, errors.New("property not found")
	}
}

/*
 * Int64
 */
func (f *Flags) Int64P(longName, shortName string, value int64, usage string, opts ...interface{}) *int64 {
	p := new(int64)
	f.Int64VarP(p, longName, shortName, value, usage, opts...)
	return p
}
func (f *Flags) Int64(name string, value int64, usage string, opts ...interface{}) *int64 {
	p := new(int64)
	f.Int64Var(p, name, value, usage, opts...)
	return p
}
func (f *Flags) Int64Var(vr *int64, name string, value int64, usage string, opts ...interface{}) {
	f.Int64VarP(vr, name, "", value, usage, opts...)
}
func (f *Flags) Int64VarP(vr *int64, longName, shortName string, value int64, usage string, opts ...interface{}) {
	f.failIfExistFlagOrAlias(longName)
	if len(shortName) >= 1 {
		f.failIfExistFlagOrAlias(shortName)
		f.addAlias(formatname(longName), shortName)
	}
	f.manageOptionalParameters(longName, opts...)
	val := value
	if v, err := f.getConfigInt64(longName); err == nil {
		val = v
	}
	l := f.forgevar(longName)
	for _, n := range l {
		if v, b := os.LookupEnv(n); b {
			if vv, err := strconv.ParseInt(v, 10, 64); err == nil {
				val = vv
			}
			break
		}
	}
	f.flagSet.Int64Var(vr, formatname(longName), val, usage)
}

/* search property in configurations files */
func (f *Flags) getConfigInt64(name string) (int64, error) {
	val := int64(0)
	found := false
	for _, filename := range f.flagConfigFiles {
		if (len(filename) > 0) && existsfile(filename) {
			/* load configuration file */
			var content []byte
			var err error = nil
			if content, err = os.ReadFile(filename); err == nil {
				/* parse configuration file */
				data, err := loadData(content)
				if err == nil {
					/* search fo name property */
					for k, v := range data {
						if k == name {
							if vv, ok := v.(int64); ok {
								val = vv
								found = true
							}
						}
					}
				}
			}
		}
	}
	if found {
		return val, nil
	} else {
		return val, errors.New("property not found")
	}
}

/*
 * String
 */
func (f *Flags) StringP(longName, shortName string, value string, usage string, opts ...interface{}) *string {
	p := new(string)
	f.StringVarP(p, longName, shortName, value, usage, opts...)
	return p
}
func (f *Flags) String(name string, value string, usage string, opts ...interface{}) *string {
	p := new(string)
	f.StringVar(p, name, value, usage, opts...)
	return p
}
func (f *Flags) StringVar(vr *string, name string, value string, usage string, opts ...interface{}) {
	f.StringVarP(vr, name, "", value, usage, opts...)
}
func (f *Flags) StringVarP(vr *string, longName, shortName string, value string, usage string, opts ...interface{}) {
	f.failIfExistFlagOrAlias(longName)
	if len(shortName) >= 1 {
		f.failIfExistFlagOrAlias(shortName)
		f.addAlias(formatname(longName), shortName)
	}
	f.manageOptionalParameters(longName, opts...)
	val := value
	if v, err := f.getConfigString(longName); err == nil {
		val = v
	}
	l := f.forgevar(longName)
	for _, n := range l {
		if v, b := os.LookupEnv(n); b {
			val = v
			break
		}
	}
	f.flagSet.StringVar(vr, formatname(longName), val, usage)
}

/*
 * StringSlice
 */
func (f *Flags) StringSliceP(longName, shortName string, value []string, usage string, opts ...interface{}) *[]string {
	p := new([]string)
	f.StringSliceVarP(p, longName, shortName, value, usage, opts...)
	return p
}
func (f *Flags) StringSlice(name string, value []string, usage string, opts ...interface{}) *[]string {
	p := new([]string)
	f.StringSliceVar(p, name, value, usage, opts...)
	return p
}
func (f *Flags) StringSliceVar(vr *[]string, name string, value []string, usage string, opts ...interface{}) {
	f.StringSliceVarP(vr, name, "", value, usage, opts...)
}
func (f *Flags) StringSliceVarP(vr *[]string, longName, shortName string, value []string, usage string, opts ...interface{}) {
	f.failIfExistFlagOrAlias(longName)
	if len(shortName) >= 1 {
		f.failIfExistFlagOrAlias(shortName)
		f.addAlias(formatname(longName), shortName)
	}
	f.manageOptionalParameters(longName, opts...)

	val := slices.Clone(value)
	if v, err := f.getConfigStringSlice(longName); err == nil {
		val = v
	}
	for _, name := range f.forgevar(longName) {
		if v, ok := os.LookupEnv(name); ok {
			val = []string{v}
			break
		}
	}
	*vr = slices.Clone(val)
	f.flagSet.Var(&stringSliceValue{value: vr}, formatname(longName), usage)
}

/*
 * IntSlice
 */
func (f *Flags) IntSliceP(longName, shortName string, value []int, usage string, opts ...interface{}) *[]int {
	p := new([]int)
	f.IntSliceVarP(p, longName, shortName, value, usage, opts...)
	return p
}
func (f *Flags) IntSlice(name string, value []int, usage string, opts ...interface{}) *[]int {
	p := new([]int)
	f.IntSliceVar(p, name, value, usage, opts...)
	return p
}
func (f *Flags) IntSliceVar(vr *[]int, name string, value []int, usage string, opts ...interface{}) {
	f.IntSliceVarP(vr, name, "", value, usage, opts...)
}
func (f *Flags) IntSliceVarP(vr *[]int, longName, shortName string, value []int, usage string, opts ...interface{}) {
	f.failIfExistFlagOrAlias(longName)
	if len(shortName) >= 1 {
		f.failIfExistFlagOrAlias(shortName)
		f.addAlias(formatname(longName), shortName)
	}
	f.manageOptionalParameters(longName, opts...)

	val := slices.Clone(value)
	if v, err := f.getConfigIntSlice(longName); err == nil {
		val = v
	}
	for _, name := range f.forgevar(longName) {
		if v, ok := os.LookupEnv(name); ok {
			if n, err := strconv.Atoi(v); err == nil {
				val = []int{n}
			}
			break
		}
	}
	*vr = slices.Clone(val)
	f.flagSet.Var(&intSliceValue{value: vr}, formatname(longName), usage)
}

/*
 * Float64Slice
 */
func (f *Flags) Float64SliceP(longName, shortName string, value []float64, usage string, opts ...interface{}) *[]float64 {
	p := new([]float64)
	f.Float64SliceVarP(p, longName, shortName, value, usage, opts...)
	return p
}
func (f *Flags) Float64Slice(name string, value []float64, usage string, opts ...interface{}) *[]float64 {
	p := new([]float64)
	f.Float64SliceVar(p, name, value, usage, opts...)
	return p
}
func (f *Flags) Float64SliceVar(vr *[]float64, name string, value []float64, usage string, opts ...interface{}) {
	f.Float64SliceVarP(vr, name, "", value, usage, opts...)
}
func (f *Flags) Float64SliceVarP(vr *[]float64, longName, shortName string, value []float64, usage string, opts ...interface{}) {
	f.failIfExistFlagOrAlias(longName)
	if len(shortName) >= 1 {
		f.failIfExistFlagOrAlias(shortName)
		f.addAlias(formatname(longName), shortName)
	}
	f.manageOptionalParameters(longName, opts...)

	val := slices.Clone(value)
	if v, err := f.getConfigFloat64Slice(longName); err == nil {
		val = v
	}
	for _, name := range f.forgevar(longName) {
		if v, ok := os.LookupEnv(name); ok {
			if n, err := strconv.ParseFloat(v, 64); err == nil {
				val = []float64{n}
			}
			break
		}
	}
	*vr = slices.Clone(val)
	f.flagSet.Var(&float64SliceValue{value: vr}, formatname(longName), usage)
}

/* search property in configurations files */
func (f *Flags) getConfigString(name string) (string, error) {
	val := string("")
	found := false
	for _, filename := range f.flagConfigFiles {
		if (len(filename) > 0) && existsfile(filename) {
			/* load configuration file */
			var content []byte
			var err error = nil
			if content, err = os.ReadFile(filename); err == nil {
				/* parse configuration file */
				data, err := loadData(content)
				if err == nil {
					/* search fo name property */
					for k, v := range data {
						if k == name {
							if vv, ok := v.(string); ok {
								val = vv
								found = true
							}
						}
					}
				}
			}
		}
	}
	if found {
		return val, nil
	} else {
		return val, errors.New("property not found")
	}
}

func (f *Flags) getConfigStringSlice(name string) ([]string, error) {
	var val []string
	found := false
	for _, filename := range f.flagConfigFiles {
		if len(filename) == 0 || !existsfile(filename) {
			continue
		}
		content, err := os.ReadFile(filename)
		if err != nil {
			continue
		}
		data, err := loadData(content)
		if err != nil {
			continue
		}
		configValue, ok := data[name]
		if !ok {
			continue
		}
		switch v := configValue.(type) {
		case string:
			val = []string{v}
			found = true
		case []string:
			val = slices.Clone(v)
			found = true
		case []interface{}:
			values := make([]string, 0, len(v))
			for _, item := range v {
				str, ok := item.(string)
				if !ok {
					return nil, fmt.Errorf("configuration value %q must contain only strings", name)
				}
				values = append(values, str)
			}
			val = values
			found = true
		}
	}
	if !found {
		return nil, errors.New("property not found")
	}
	return val, nil
}

func (f *Flags) getConfigIntSlice(name string) ([]int, error) {
	var val []int
	found := false
	for _, filename := range f.flagConfigFiles {
		if len(filename) == 0 || !existsfile(filename) {
			continue
		}
		content, err := os.ReadFile(filename)
		if err != nil {
			continue
		}
		data, err := loadData(content)
		if err != nil {
			continue
		}
		configValue, ok := data[name]
		if !ok {
			continue
		}
		var values []interface{}
		switch v := configValue.(type) {
		case int:
			values = []interface{}{v}
		case int64:
			values = []interface{}{v}
		case float64:
			values = []interface{}{v}
		case []int:
			val = slices.Clone(v)
			found = true
			continue
		case []interface{}:
			values = v
		default:
			continue
		}
		parsed := make([]int, 0, len(values))
		for _, item := range values {
			n, err := configInt(item)
			if err != nil {
				return nil, fmt.Errorf("invalid integer in configuration value %q: %w", name, err)
			}
			parsed = append(parsed, n)
		}
		val = parsed
		found = true
	}
	if !found {
		return nil, errors.New("property not found")
	}
	return val, nil
}

func configInt(value interface{}) (int, error) {
	var text string
	switch v := value.(type) {
	case int:
		return v, nil
	case int64:
		text = strconv.FormatInt(v, 10)
	case float64:
		if math.Trunc(v) != v {
			return 0, fmt.Errorf("%v is not an integer", v)
		}
		text = strconv.FormatFloat(v, 'f', 0, 64)
	default:
		return 0, fmt.Errorf("%T is not an integer", value)
	}
	n, err := strconv.ParseInt(text, 10, strconv.IntSize)
	return int(n), err
}

func (f *Flags) getConfigFloat64Slice(name string) ([]float64, error) {
	var val []float64
	found := false
	for _, filename := range f.flagConfigFiles {
		if len(filename) == 0 || !existsfile(filename) {
			continue
		}
		content, err := os.ReadFile(filename)
		if err != nil {
			continue
		}
		data, err := loadData(content)
		if err != nil {
			continue
		}
		configValue, ok := data[name]
		if !ok {
			continue
		}
		var values []interface{}
		switch v := configValue.(type) {
		case float64, float32, int, int64:
			values = []interface{}{v}
		case []float64:
			val = slices.Clone(v)
			found = true
			continue
		case []interface{}:
			values = v
		default:
			continue
		}
		parsed := make([]float64, 0, len(values))
		for _, item := range values {
			n, err := configFloat64(item)
			if err != nil {
				return nil, fmt.Errorf("invalid float64 in configuration value %q: %w", name, err)
			}
			parsed = append(parsed, n)
		}
		val = parsed
		found = true
	}
	if !found {
		return nil, errors.New("property not found")
	}
	return val, nil
}

func configFloat64(value interface{}) (float64, error) {
	switch v := value.(type) {
	case float64:
		return v, nil
	case float32:
		return float64(v), nil
	case int:
		return float64(v), nil
	case int64:
		return float64(v), nil
	default:
		return 0, fmt.Errorf("%T is not a float64", value)
	}
}

/*
 * TextVar
 */
/*
type TextUnmarshaler interface {
	UnmarshalText(text []byte) error
}
type TextMarshaler interface {
	MarshalText() (text []byte, err error)
}
*/

type TextVarInterface interface {
	UnmarshalText(text []byte) error
	MarshalText() (text []byte, err error)
}

// func (f *Flags) TextVar(p encoding.TextUnmarshaler, name string, value encoding.TextMarshaler, usage string, opts ...interface{}) {
func (f *Flags) TextVar(p TextVarInterface, name string, value TextVarInterface, usage string, opts ...interface{}) {
	f.failIfExistFlagOrAlias(name)
	f.manageOptionalParameters(name, opts...)
	val, err := value.MarshalText()
	if err != nil {
		panic("can not Marshal text")
	}
	if v, err := f.getConfigString(name); err == nil {
		val = []byte(v)
	}
	l := f.forgevar(name)
	for _, n := range l {
		if v, b := os.LookupEnv(n); b {
			val = []byte(v)
			break
		}
	}
	err = value.UnmarshalText(val)
	if err != nil {
		panic("can not Unmarshal bytes")
	}
	f.flagSet.TextVar(p, formatname(name), value, usage)
}

/*
 * Uint
 */
func (f *Flags) UintP(longName, shortName string, value uint, usage string, opts ...interface{}) *uint {
	p := new(uint)
	f.UintVarP(p, longName, shortName, value, usage, opts...)
	return p
}
func (f *Flags) Uint(name string, value uint, usage string, opts ...interface{}) *uint {
	p := new(uint)
	f.UintVar(p, name, value, usage, opts...)
	return p
}
func (f *Flags) UintVar(vr *uint, name string, value uint, usage string, opts ...interface{}) {
	f.UintVarP(vr, name, "", value, usage, opts...)
}
func (f *Flags) UintVarP(vr *uint, longName, shortName string, value uint, usage string, opts ...interface{}) {
	f.failIfExistFlagOrAlias(longName)
	if len(shortName) >= 1 {
		f.failIfExistFlagOrAlias(shortName)
		f.addAlias(formatname(longName), shortName)
	}
	f.manageOptionalParameters(longName, opts...)
	val := value
	if v, err := f.getConfigUint(longName); err == nil {
		val = v
	}
	l := f.forgevar(longName)
	for _, n := range l {
		if v, b := os.LookupEnv(n); b {
			if vv, err := strconv.ParseUint(v, 10, 64); err == nil {
				val = uint(vv)
			}
			break
		}
	}
	f.flagSet.UintVar(vr, formatname(longName), val, usage)
}

/* search property in configurations files */
func (f *Flags) getConfigUint(name string) (uint, error) {
	val := uint(0)
	found := false
	for _, filename := range f.flagConfigFiles {
		if (len(filename) > 0) && existsfile(filename) {
			/* load configuration file */
			var content []byte
			var err error = nil
			if content, err = os.ReadFile(filename); err == nil {
				/* parse configuration file */
				data, err := loadData(content)
				if err == nil {
					/* search fo name property */
					for k, v := range data {
						if k == name {
							if vv, ok := v.(uint); ok {
								val = vv
								found = true
							}
						}
					}
				}
			}
		}
	}
	if found {
		return val, nil
	} else {
		return val, errors.New("property not found")
	}
}

/*
 * Uint64
 */
func (f *Flags) Uint64P(longName, shortName string, value uint64, usage string, opts ...interface{}) *uint64 {
	p := new(uint64)
	f.Uint64VarP(p, longName, shortName, value, usage, opts...)
	return p
}
func (f *Flags) Uint64(name string, value uint64, usage string, opts ...interface{}) *uint64 {
	p := new(uint64)
	f.Uint64Var(p, name, value, usage, opts...)
	return p
}
func (f *Flags) Uint64Var(vr *uint64, name string, value uint64, usage string, opts ...interface{}) {
	f.Uint64VarP(vr, name, "", value, usage, opts...)
}
func (f *Flags) Uint64VarP(vr *uint64, longName, shortName string, value uint64, usage string, opts ...interface{}) {
	f.failIfExistFlagOrAlias(longName)
	if len(shortName) >= 1 {
		f.failIfExistFlagOrAlias(shortName)
		f.addAlias(formatname(longName), shortName)
	}
	f.manageOptionalParameters(longName, opts...)
	val := value
	if v, err := f.getConfigUint64(longName); err == nil {
		val = v
	}
	l := f.forgevar(longName)
	for _, n := range l {
		if v, b := os.LookupEnv(n); b {
			if vv, err := strconv.ParseUint(v, 10, 64); err == nil {
				val = vv
			}
			break
		}
	}
	f.flagSet.Uint64Var(vr, formatname(longName), val, usage)
}

/* search property in configurations files */
func (f *Flags) getConfigUint64(name string) (uint64, error) {
	val := uint64(0)
	found := false
	for _, filename := range f.flagConfigFiles {
		if (len(filename) > 0) && existsfile(filename) {
			/* load configuration file */
			var content []byte
			var err error = nil
			if content, err = os.ReadFile(filename); err == nil {
				/* parse configuration file */
				data, err := loadData(content)
				if err == nil {
					/* search fo name property */
					for k, v := range data {
						if k == name {
							if vv, ok := v.(uint64); ok {
								val = vv
								found = true
							}
						}
					}
				}
			}
		}
	}
	if found {
		return val, nil
	} else {
		return val, errors.New("property not found")
	}
}

/*
 * Generic
 */
func (f *Flags) Var(value flag.Value, name string, usage string, opts ...interface{}) {
	f.VarP(value, name, "", usage, opts...)
}

func (f *Flags) VarP(value flag.Value, longName, shortName string, usage string, opts ...interface{}) {
	f.failIfExistFlagOrAlias(longName)
	if len(shortName) >= 1 {
		f.failIfExistFlagOrAlias(shortName)
		f.addAlias(formatname(longName), shortName)
	}
	f.manageOptionalParameters(longName, opts...)
	val := value
	l := f.forgevar(longName)
	for _, n := range l {
		if v, b := os.LookupEnv(n); b {
			val.Set(v)
			break
		}
	}
	f.flagSet.Var(val, formatname(longName), usage)
}

/*
 * Helper functions
 */

func loadFromFTP(name string) ([]byte, error) {
	var user, pass, host, port, file string
	port = "21"

	re := regexp.MustCompile("ftp://([^:]+):([^@]+)@([^:]+):([0-9]+)(.+)$")
	m := re.FindStringSubmatch(name)
	if len(m) == 6 {
		user = m[1]
		pass = m[2]
		host = m[3]
		port = m[4]
		file = m[5]
	} else {
		re := regexp.MustCompile("ftp://([^:]+):([^@]+)@([^/]+)(.+)$")
		m := re.FindStringSubmatch(name)
		if len(m) == 5 {
			user = m[1]
			pass = m[2]
			host = m[3]
			file = m[4]
		} else {
			return []byte(""), errors.New("FTP: not a valid url")
		}
	}

	c, err := ftp.Dial(host+":"+port, ftp.DialWithTimeout(time.Duration(15)*time.Second))
	if err != nil {
		return []byte(""), errors.New("FTP: can not connect")
	}

	err = c.Login(user, pass)
	if err != nil {
		return []byte(""), errors.New("FTP: wrong credentials")
	}
	defer func() { c.Quit() }()

	r, err := c.Retr(file)
	if err != nil {
		return []byte(""), errors.New("FTP: can not get file")
	}
	defer r.Close()

	buf, err := io.ReadAll(r)
	return buf, err
}

func getHostKey(host string) ssh.PublicKey {
	// parse OpenSSH known_hosts file
	// ssh or use ssh-keyscan to get initial key
	file, _ := os.Open(filepath.Join(os.Getenv("HOME"), ".ssh", "known_hosts"))
	defer file.Close()
	scanner := bufio.NewScanner(file)
	var hostKey ssh.PublicKey
	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), " ")
		if len(fields) != 3 {
			continue
		}
		if strings.Contains(fields[0], host) {
			hostKey, _, _, _, _ = ssh.ParseAuthorizedKey(scanner.Bytes())
			break
		}
	}
	return hostKey
}

func loadFromSFTP(name string) ([]byte, error) {
	var user, pass, host, port, file string
	port = "22"

	re := regexp.MustCompile("sftp://([^:]+):([^@]+)@([^:]+):([0-9]+)(.+)$")
	m := re.FindStringSubmatch(name)
	if len(m) == 6 {
		user = m[1]
		pass = m[2]
		host = m[3]
		port = m[4]
		file = m[5]
	} else {
		re := regexp.MustCompile("sftp://([^:]+):([^@]+)@([^/]+)(.+)$")
		m := re.FindStringSubmatch(name)
		if len(m) == 5 {
			user = m[1]
			pass = m[2]
			host = m[3]
			if strings.Contains(host, ":") {
				h := strings.Split(host, ":")
				host = h[0]
				port = h[1]
			}
			file = m[4]
		} else {
			re := regexp.MustCompile("sftp://([^:]+)@([^/]+)(.+)$")
			m := re.FindStringSubmatch(name)
			if len(m) == 4 {
				user = m[1]
				host = m[2]
				if strings.Contains(host, ":") {
					h := strings.Split(host, ":")
					host = h[0]
					port = h[1]
				}
				file = m[3]
			} else {
				return []byte(""), errors.New("SFTP: not a valid url")
			}
		}
	}

	/*hostKey := */
	getHostKey(host)
	var auths []ssh.AuthMethod

	// Try to use $SSH_AUTH_SOCK which contains the path of the unix file socket that the sshd agent uses
	// for communication with other processes.
	if aconn, err := net.Dial("unix", os.Getenv("SSH_AUTH_SOCK")); err == nil {
		auths = append(auths, ssh.PublicKeysCallback(agent.NewClient(aconn).Signers))
	}

	// Use password authentication if provided
	if pass != "" {
		auths = append(auths, ssh.Password(pass))
	}

	// Initialize client configuration
	config := ssh.ClientConfig{
		User: user,
		Auth: auths,
		// Uncomment to ignore host key check
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		//HostKeyCallback: ssh.FixedHostKey(hostKey),
	}

	conn, err := ssh.Dial("tcp", host+":"+port, &config)
	if err != nil {
		return []byte(""), errors.New("SFTP: can not connect")
	}
	defer conn.Close()

	sc, err := sftp.NewClient(conn)
	if err != nil {
		return []byte(""), errors.New("SFTP: can not open sub system")
	}
	defer sc.Close()

	srcFile, err := sc.OpenFile(file, (os.O_RDONLY))
	if err != nil {
		return []byte(""), errors.New("SFTP: can not open remote file")
	}
	defer srcFile.Close()

	buf, err := io.ReadAll(srcFile)
	return buf, err
}

func load(name string) ([]byte, error) {
	var content []byte
	var err error
	if name == "-" { // Read from stdin
		content, err = io.ReadAll(os.Stdin)
	} else {
		if strings.HasPrefix(name, "ftp://") { // read from ftp url
			if content, err = loadFromFTP(name); err == nil {
				return content, nil
			} else {
				return []byte(""), err
			}
		}
		if strings.HasPrefix(name, "sftp://") { // read from sftp url
			if content, err = loadFromSFTP(name); err == nil {
				return content, nil
			} else {
				return []byte(""), err
			}
		}
		if strings.HasPrefix(name, "http://") || strings.HasPrefix(name, "https://") { // read from http(s) url
			client := &http.Client{
				CheckRedirect: func(req *http.Request, via []*http.Request) error {
					if len(via) >= 5 {
						return fmt.Errorf("too many redirects")
					}
					return nil
				},
				Transport: &http.Transport{
					TLSClientConfig: &tls.Config{
						InsecureSkipVerify: true,
					},
				},
			}
			var res *http.Response
			if res, err = client.Get(name); err == nil { // read from URL from web server
				defer res.Body.Close()
				if res.StatusCode != 204 { // if status code is 204, there is no content to read
					content, err = io.ReadAll(res.Body)
				}
				if err == nil && res.StatusCode != 200 && res.StatusCode != 204 {
					err = errors.New(http.StatusText(res.StatusCode))
					return []byte(""), err
				}
				return content, nil
			} else {
				return []byte(""), err
			}
		}
		if after, ok := strings.CutPrefix(name, "file://"); ok { // read from file url
			name = after
		}
		if content, err = os.ReadFile(name); err == nil { // Read from file
			return content, nil
		}

		err = nil
		var txt string
		var b bool
		if txt, b = os.LookupEnv(name); b { // Read directly from variable env
			content = []byte(txt)
		} else if txt, b = os.LookupEnv(strings.ToUpper(strings.ReplaceAll(name, "-", "_"))); b { // Read from uppcase variable env
			content = []byte(txt)
		} else { // Read directly the content of parameter
			content = []byte(name)
			if len(content) == 0 {
				err = errors.New("can not get datas")
			}
		}
	}
	return content, err
}

// existsfile return if the given path exists and is a regular file
func existsfile(path string) bool {
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	if !fi.Mode().IsRegular() {
		return false
	}
	return true
}

// remove duplicate strings from slice
func removeDuplicateStr(strSlice []string) []string {
	allKeys := make(map[string]bool)
	list := []string{}
	for _, item := range strSlice {
		if _, value := allKeys[item]; !value {
			allKeys[item] = true
			list = append(list, item)
		}
	}
	return list
}

/*
Declaration example with function
	test := client.StringP("test", "t", "", "This is a test", false, func(key string, val interface{}) {
		fmt.Println("key=", key)
		fmt.Println("val=", val)
	})

Example with Bool
	noheader = f.Bool("noheader", false, "For no header for dump", true, false, func(key string, val interface{}) {
		if fmt.Sprintf("%s", val) == "true" {
			os.Setenv("NOHEADER", "1")
		}
	})
*/
