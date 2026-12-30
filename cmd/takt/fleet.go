package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"takt.now/takt/internal/coord"
	"takt.now/takt/internal/discover"
	"takt.now/takt/internal/install"
	"takt.now/takt/internal/link"
	"takt.now/takt/internal/model"
	"takt.now/takt/internal/paths"
	"takt.now/takt/internal/sysinstall"
	"takt.now/takt/internal/worker"
)

type mergeOptions struct {
	yes  *bool
	name *string
}

func defineMergeFlags(fs *flag.FlagSet) *mergeOptions {
	return &mergeOptions{
		yes:  fs.Bool("yes", false, "Don't ask before merging. The other coordinator still has to approve"),
		name: fs.String("name", "", "This machine's name in the other fleet, when that one has a machine of its name"),
	}
}

// runFleet is `takt fleet`: merge this fleet into another one on the
// network, or keep the two apart on purpose.
func runFleet(stateDir string, args []string) {
	if len(args) == 0 {
		fatal(usageErr("fleet", "say what to do: merge or separate"))
	}
	switch args[0] {
	case "separate":
		name := oneArg("fleet separate", args[1:], "name the other fleet's coordinator")
		if err := coord.NewClient(stateDir).KeepSeparate(context.Background(), name); err != nil {
			fatal(err)
		}
		fmt.Printf("takt: %s's fleet stays separate, and this fleet no longer mentions it\n", name)
	case "merge":
		fs := newFlags("fleet merge")
		o := defineMergeFlags(fs)
		parseFlags("fleet merge", fs, nameLast(args[1:]))
		target := oneArg("fleet merge", fs.Args(), "name the coordinator of the fleet to merge into")
		runMerge(target, o)
	default:
		fatal(usageErr("fleet", fmt.Sprintf("there's no takt fleet %s: merge or separate", args[0])))
	}
}

// nameLast puts a leading name after the options, where the flag package
// looks for it: NAME --yes works as --yes NAME does.
func nameLast(args []string) []string {
	if len(args) < 2 || strings.HasPrefix(args[0], "-") {
		return args
	}
	return append(slices.Clone(args[1:]), args[0])
}

// mergePlan is what the administrator's step carries out. It holds tokens:
// it goes over in a file only its writer reads, which that step removes.
type mergePlan struct {
	Self    link.WorkerConfig            `json:"self"`
	Workers map[string]link.WorkerConfig `json:"workers"`
}

// runMerge makes this machine, a coordinator, a worker of target's fleet,
// and brings its connected workers along.
func runMerge(target string, o *mergeOptions) {
	ctx := context.Background()
	if runtime.GOOS == "windows" {
		fatal(errors.New("a coordinator on Windows can't become a worker with this yet: remove Takt here (takt uninstall), then run the installer and join the other fleet"))
	}
	client := coord.NewClient("")
	st, err := client.Status(ctx)
	if err != nil || !coord.IsCoordinatorMachine(coord.DefaultStateDir()) || !runsHere(st) {
		fatal(fmt.Errorf("this machine runs no coordinator: run takt fleet merge on the coordinator of the fleet that goes away, and name the one that stays"))
	}
	if p := nixUnit(); p != "" {
		fatal(fmt.Errorf("%s is this machine's Nix configuration's: make it a worker there, then join it with takt join-command's line", p))
	}
	into, err := findFleet(target)
	if err != nil {
		fatal(err)
	}
	if ownFleetPin() == into.pin {
		fatal(fmt.Errorf("%s is this fleet's own coordinator: name the one that stays", target))
	}
	if busy := unfinished(st); busy != "" {
		fatal(errors.New(busy))
	}
	self, with, left := mergeMachines(st)
	if *o.name != "" {
		self.Name = cleanName(*o.name)
	}
	fmt.Printf("This merges %s's fleet into %s's (%s):\n", self.Name, into.name, into.addr)
	fmt.Printf("  %s stops being a coordinator and becomes a worker there.\n", self.Name)
	if len(with) > 0 {
		fmt.Printf("  %s %s with it.\n", andList(machineNames(with)), map[bool]string{true: "moves", false: "move"}[len(with) == 1])
	}
	if len(left) > 0 {
		fmt.Printf("  Not connected here, so not moved: %s. After the merge, Takt says which of them %s's fleet lacks.\n", andList(left), into.name)
	}
	fmt.Printf("  Job history stays on this machine and doesn't move, and trust is set again on %s.\n", into.name)
	if !*o.yes && !confirm("Merge?") {
		fatal(errors.New("nothing changed"))
	}

	// No job may start while the machines change fleets.
	if err := client.Drain(ctx); err != nil {
		fatal(err)
	}
	undo := func(err error) {
		if e := client.CancelDrain(ctx); e != nil {
			err = fmt.Errorf("%w (and starting jobs again failed: %v; restart Takt here)", err, e)
		}
		fatal(err)
	}
	if st, err = client.Status(ctx); err != nil {
		undo(err)
	}
	if busy := unfinished(st); busy != "" {
		undo(errors.New(busy))
	}
	ans, err := askToMerge(ctx, into, self, with)
	if err != nil {
		undo(err)
	}
	if st, err = client.Status(ctx); err != nil {
		undo(err)
	}
	if busy := unfinished(st); busy != "" { // a --here job starts through a drain
		undo(fmt.Errorf("%s. %s approved this machine already: remove it there, or merge again under another name", busy, into.name))
	}
	plan := planMerge(into, self.Name, ans)
	for _, m := range with {
		if _, ok := plan.Workers[m.Name]; !ok {
			fmt.Printf("takt: %s's fleet has a machine called %s already, or runs an older Takt: %s doesn't move\n", into.name, m.Name, m.Name)
		}
	}
	if err := finishMerge(plan, into.name); err != nil {
		undo(fmt.Errorf("%w. The merge didn't finish. To try again, first run on %s: takt remove %s", err, into.name, self.Name))
	}
	if len(left) > 0 {
		fmt.Print(notMoved(left, fleetNames(into.pin), into.name))
	}
}

// fleetNames are the machines of the fleet with that pin, which this machine
// has just joined, or nil when it doesn't answer in time.
func fleetNames(pin string) []string {
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(time.Second) {
		if ownFleetPin() != pin {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		st, err := coord.NewClient("").Status(ctx)
		cancel()
		if err != nil {
			continue
		}
		var names []string
		for _, m := range st.Machines {
			names = append(names, m.Name)
		}
		return names
	}
	return nil
}

// notMoved says what to do about the machines that weren't connected: most
// are often in the other fleet, which is why they weren't connected here.
func notMoved(left, there []string, into string) string {
	if there == nil {
		return fmt.Sprintf("takt: couldn't check which of %s are in %s's fleet: takt status shows them. On any it lacks, run the installer.\n", andList(left), into)
	}
	var in, out []string
	for _, l := range left {
		if slices.Contains(there, l) {
			in = append(in, l)
		} else {
			out = append(out, l)
		}
	}
	text := ""
	if len(in) > 0 {
		text += fmt.Sprintf("takt: in %s's fleet already: %s\n", into, andList(in))
	}
	if len(out) > 0 {
		text += fmt.Sprintf("takt: not in %s's fleet: %s. To add one, run the installer there.\n", into, andList(out))
	}
	return text
}

// runsHere says whether the coordinator that answered is this machine's.
func runsHere(st model.StatusSummary) bool {
	if cfg, ok := worker.JoinedTo(); ok {
		return link.IsLocalURL(cfg.URL)
	}
	return true
}

// ownFleetPin is this machine's coordinator's key pin. Only Takt's account
// reads the key itself; this machine's worker's config names the pin too.
func ownFleetPin() string {
	if cfg, ok := worker.JoinedTo(); ok {
		return cfg.Pin
	}
	pin, _ := link.OwnPin(coord.DefaultStateDir())
	return pin
}

// nixUnit is the coordinator's unit when Nix owns it, which Takt can't edit.
func nixUnit() string {
	p := "/etc/systemd/system/takt.service"
	if real, err := filepath.EvalSymlinks(p); err == nil && strings.HasPrefix(real, "/nix/store/") {
		return p
	}
	return ""
}

// unfinished says which jobs a merge would lose, or "".
func unfinished(st model.StatusSummary) string {
	var jobs []string
	for _, j := range slices.Concat(st.Running, st.Queued) {
		jobs = append(jobs, fmt.Sprintf("\n  %s  %s (%s)", j.ID, j.Kind, j.State))
	}
	for _, u := range st.Uploads {
		jobs = append(jobs, "\n  "+u.Name+" (its files are arriving)")
	}
	if len(jobs) == 0 {
		return ""
	}
	return "this fleet has unfinished jobs, which would be lost. Wait for them, or stop them with takt cancel, then merge again:" + strings.Join(jobs, "")
}

// mergeMachines are this machine, the workers that can move with it, and
// the names of those that can't now.
func mergeMachines(st model.StatusSummary) (self coord.PairMachine, with []coord.PairMachine, left []string) {
	self = coord.PairMachine{Name: cleanName(worker.DefaultMachineName()), OS: runtime.GOOS, Arch: runtime.GOARCH, RunJobs: true}
	for _, m := range st.Machines {
		p := coord.PairMachine{Name: m.Name, OS: m.OS, Arch: m.Arch, RunJobs: m.PausedSince.IsZero(), AutoSleep: m.AutoSleep, Interactive: m.Interactive}
		switch {
		case m.Coordinator:
			self = p
		case m.Online:
			with = append(with, p)
		default:
			left = append(left, m.Name)
		}
	}
	return self, with, left
}

func machineNames(ms []coord.PairMachine) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m.Name)
	}
	return out
}

// bringsText names the machines a merging fleet brings along.
func bringsText(p coord.PairRequest) string {
	if len(p.With) == 0 {
		return ""
	}
	return ", with " + andList(machineNames(p.With))
}

// findFleet finds the fleet target names: heard on the network, or asked at
// that address.
func findFleet(target string) (offer, error) {
	return pickFleet(findCoordinators(3*time.Second), target)
}

// pickFleet is the one in offers that target names, else the one at the
// address target.
func pickFleet(offers []offer, target string) (offer, error) {
	picked := matching(offers, target)
	if len(picked) == 0 {
		// Not heard on this network (multicast blocked, another subnet):
		// ask the name itself.
		addr := target
		if _, _, err := net.SplitHostPort(addr); err != nil {
			addr = net.JoinHostPort(strings.Trim(addr, "[]"), "7743")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		got, err := discover.Probe(ctx, addr)
		cancel()
		debugDiscover("asked %s directly: name %q, err %v", addr, got.Name, err)
		if err == nil {
			picked = append(picked, offer{name: got.Name, addr: addr, pin: got.Pin, via: "its address"})
		}
	}
	if len(picked) != 1 {
		var names []string
		for _, o := range offers {
			names = append(names, o.name+" ("+o.addr+")")
		}
		if len(names) == 0 {
			names = []string{"none"}
		}
		return offer{}, fmt.Errorf("found no single fleet named %s here (found: %s)", target, strings.Join(names, ", "))
	}
	return picked[0], nil
}

func matching(offers []offer, target string) []offer {
	var out []offer
	for _, o := range offers {
		host, _, _ := net.SplitHostPort(o.addr)
		if o.name == target || o.addr == target || host == target {
			out = append(out, o)
		}
	}
	return out
}

// askToMerge asks into's coordinator to let the machines in, and waits for
// someone to approve it there.
func askToMerge(ctx context.Context, into offer, self coord.PairMachine, with []coord.PairMachine) (coord.PairAnswer, error) {
	id, code, err := coord.AskToJoin(ctx, into.addr, into.pin, into.name, coord.PairRequest{Machine: self.Name, OS: self.OS, Arch: self.Arch, RunJobs: self.RunJobs, AutoSleep: self.AutoSleep, Interactive: self.Interactive, Fleet: ownFleetPin(), With: with})
	if err != nil {
		if strings.Contains(err.Error(), "is in the fleet already") {
			err = fmt.Errorf("%w (--name gives this one another; or, if that is this machine's old entry, remove it there)", err)
		}
		return coord.PairAnswer{}, fmt.Errorf("asking %s: %w", into.name, err)
	}
	fmt.Printf("\nApprove it on %s with the code %s: takt approve %s there, or its dashboard.\n%s\n", into.name, code, code, approvalWaitLine(coord.PairWait))
	return awaitApproval(ctx, into, id)
}

// awaitApproval waits until someone approves request id on o's coordinator.
func awaitApproval(ctx context.Context, o offer, id string) (coord.PairAnswer, error) {
	for deadline := time.Now().Add(coord.PairWait); time.Now().Before(deadline); time.Sleep(2 * time.Second) {
		var a coord.PairAnswer
		if err := pinnedJSON(ctx, o.pin, "GET", "https://"+o.addr+"/pair/"+id, nil, &a); err != nil {
			continue
		}
		switch a.State {
		case "approved":
			return a, nil
		case "denied":
			return a, fmt.Errorf("%s denied this machine", o.name)
		case "expired":
			return a, errors.New("the request expired; run this again")
		}
	}
	return coord.PairAnswer{}, errors.New("nobody approved it in time; run this again")
}

func planMerge(into offer, self string, a coord.PairAnswer) mergePlan {
	cfg := func(name, token string) link.WorkerConfig {
		c := link.WorkerConfig{URL: "https://" + into.addr, URLs: append([]string{"https://" + into.addr}, a.URLs...), Token: token, Pin: into.pin, Name: name}
		c.URLs = c.Addresses()
		return c
	}
	p := mergePlan{Self: cfg(self, a.Token), Workers: map[string]link.WorkerConfig{}}
	for name, token := range a.With {
		p.Workers[name] = cfg(name, token)
	}
	return p
}

// finishMerge carries the plan out, as an administrator where Takt runs for
// the whole machine.
func finishMerge(p mergePlan, into string) error {
	if _, ok := paths.SystemInstall(); ok && os.Geteuid() != 0 {
		f, err := os.CreateTemp("", "takt-merge-*")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		err = json.NewEncoder(f).Encode(p)
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
		fmt.Println("takt: changing this machine's services needs an administrator")
		return runAsAdmin([]string{"system", "merge", "--plan", f.Name(), "--into", into})
	}
	return carryOutMerge(p, into)
}

// carryOutMerge sends the workers over, stops the coordinator here and joins
// this machine to the other one.
func carryOutMerge(p mergePlan, into string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if len(p.Workers) > 0 {
		stayed, err := coord.NewClient("").MoveWorkers(ctx, p.Workers)
		if err != nil {
			return fmt.Errorf("moving the workers: %w", err)
		}
		for name := range p.Workers {
			if why := stayed[name]; why != "" {
				fmt.Printf("takt: %s didn't move (%s): run the installer there to join it\n", name, why)
			} else {
				fmt.Printf("takt: %s moved to %s's fleet\n", name, into)
			}
		}
	}
	if _, ok := paths.SystemInstall(); ok {
		exe, _ := os.Executable()
		sys, res, err := sysinstall.Install(sysinstall.Options{WorkerOnly: true, Exe: exe, Out: os.Stdout})
		if err != nil {
			return err
		}
		for _, n := range res.Notes {
			fmt.Println("takt: note: " + n)
		}
		setupContainersSlice(sys)
	} else if err := install.RemoveCoordinator(); err != nil {
		return err
	}
	if err := worker.Join(p.Self); err != nil {
		return err
	}
	if err := coord.RemoveRegistry(coord.DefaultStateDir()); err != nil {
		fmt.Printf("takt: couldn't remove the old fleet's container images: %v\n", err)
	}
	fmt.Printf("takt: merged. %s is a worker of %s's fleet now; takt status shows it\n", p.Self.Name, into)
	return nil
}

// runSystemMerge is takt system merge: finishMerge's administrator step.
func runSystemMerge(args []string) {
	fs := flag.NewFlagSet("system merge", flag.ExitOnError)
	file := fs.String("plan", "", "What to do, in a file this removes")
	into := fs.String("into", "", "The other coordinator's name")
	_ = fs.Parse(args)
	if os.Geteuid() != 0 {
		fatal(sysinstall.ErrNeedAdmin)
	}
	data, err := os.ReadFile(*file)
	_ = os.Remove(*file)
	if err != nil {
		fatal(err)
	}
	var p mergePlan
	if err := json.Unmarshal(data, &p); err != nil || p.Self.Token == "" || p.Self.Pin == "" {
		fatal(errors.New("that isn't a merge plan (takt fleet merge makes one)"))
	}
	if err := carryOutMerge(p, *into); err != nil {
		fatal(err)
	}
}

// confirm asks a question whose answer is no unless someone says yes.
func confirm(q string) bool {
	if !isTerminal() {
		return false
	}
	fmt.Printf("%s [y/N]: ", q)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "y")
}

// secondFleetWarning is what the installer and takt setup say before they
// start a fleet beside another; "" when there is none.
func secondFleetWarning(offers []offer) string {
	if len(offers) == 0 {
		return ""
	}
	names := make([]string, len(offers))
	for i, o := range offers {
		names[i] = o.name
	}
	return fmt.Sprintf("There is a fleet here already, on %s. If it is yours, join it instead: separate fleets don't share jobs. If it is someone else's, start your own.", andList(names))
}

const separateHint = "another fleet runs here already: join it with --fleet <name>, or start a separate one with --separate"

// confirmSetup has takt setup ask before it starts a coordinator beside
// another fleet's; a machine with a role already keeps it.
func confirmSetup(asCoordinator, separate bool) {
	if separate || coordinatorRuns(coord.DefaultStateDir()) {
		return
	}
	if _, err := os.Stat(worker.LinkConfigPath()); err == nil && !asCoordinator {
		return
	}
	warning := secondFleetWarning(findCoordinators(3 * time.Second))
	if warning == "" {
		return
	}
	fmt.Println(warning)
	if !confirm("Start another fleet here?") {
		fatal(errors.New("nothing changed: " + separateHint + ". The installer joins this machine: curl -fsSL https://takt.now/install | sh"))
	}
}
