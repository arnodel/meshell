package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"syscall"
)

type StdStreams struct {
	In       io.Reader
	Out, Err io.Writer
}

// A Command can be run in a shell.  If it can't be started, StartJob reports it to
// the error stream and returns a job that has already failed.
//
// The job may use the shell until its Wait method returns, so commands that run at
// the same time must be given different shells (see SubshellCommand).
type Command interface {
	StartJob(*Shell, StdStreams) RunningJob
	// String() string
}

type RunningJob interface {
	Wait() JobOutcome
	Signal(os.Signal)
	String() string
}

type JobOutcome struct {
	ExitCode int
}

func (r JobOutcome) Success() bool {
	return r.ExitCode == 0
}

// failedJob reports the error and returns a finished job with the exit code.
func failedJob(std StdStreams, code int, err error) RunningJob {
	fmt.Fprintf(std.Err, "meshell: %s\n", err)
	return &ImmediateRunningJob{name: "failed", outcome: JobOutcome{ExitCode: code}}
}

// commandNotStarted returns a failed job for an external command.
func commandNotStarted(std StdStreams, name string, err error) RunningJob {
	code := 126
	if errors.Is(err, exec.ErrNotFound) {
		code = 127
		err = errors.New("command not found")
	} else if errors.Is(err, fs.ErrNotExist) {
		code = 127
	}
	return failedJob(std, code, fmt.Errorf("%s: %w", name, withoutPath(err)))
}

type AssignDef struct {
	Name string
	Val  ValueDef
}

//
// Simple Command
//

type SimpleCommand struct {
	CmdName ValueDef
	Args    []ValueDef
	Assigns []AssignDef
}

var _ Command = (*SimpleCommand)(nil)

func (d *SimpleCommand) StartJob(sh *Shell, std StdStreams) RunningJob {
	var env []string
	if len(d.Assigns) > 0 {
		env = os.Environ()
		for _, varDef := range d.Assigns {
			val, err := varDef.Val.Value(sh, std)
			if err != nil {
				return failedJob(std, 1, err)
			}
			env = append(env, fmt.Sprintf("%s=%s", varDef.Name, val))
		}
	}
	cmdName, err := d.CmdName.Value(sh, std)
	if err != nil {
		return failedJob(std, 1, err)
	}
	var args []string
	for _, valDef := range d.Args {
		chunk, err := valDef.Values(sh, std)
		if err != nil {
			return failedJob(std, 1, err)
		}
		args = append(args, chunk...)
	}
	if cmd := sh.GetFunction(cmdName); cmd != nil {
		return CallFunction(sh, std, cmd, cmdName, args)
	}
	if f := builtins[cmdName]; f != nil {
		code, err := f(sh, args)
		if err != nil {
			return failedJob(std, 1, fmt.Errorf("%s: %w", cmdName, err))
		}
		return &ImmediateRunningJob{name: cmdName, outcome: JobOutcome{ExitCode: code}}
	}
	cmdPath, err := LookPath(sh.GetVar("PATH"), sh.GetCwd(), cmdName)
	if err != nil {
		return commandNotStarted(std, cmdName, err)
	}
	cmd := exec.Command(cmdPath, args...)
	cmd.Dir = sh.GetCwd()
	cmd.Stdin = std.In
	cmd.Stdout = std.Out
	cmd.Stderr = std.Err
	cmd.Env = env
	err = cmd.Start()
	if err != nil {
		return commandNotStarted(std, cmdName, err)
	}
	return &ExecJob{cmd: cmd}
}

type ExecJob struct {
	cmd *exec.Cmd
}

var _ RunningJob = (*ExecJob)(nil)

func (j *ExecJob) Wait() JobOutcome {
	err := j.cmd.Wait()
	status, ok := j.cmd.ProcessState.Sys().(syscall.WaitStatus)
	if ok && status.Signaled() {
		return JobOutcome{ExitCode: 128 + int(status.Signal())}
	}
	code := j.cmd.ProcessState.ExitCode()
	if err != nil && code == 0 {
		code = 1
	}
	return JobOutcome{ExitCode: code}
}

func (j *ExecJob) Signal(sig os.Signal) {
	j.cmd.Process.Signal(sig)
}

func (j *ExecJob) String() string {
	return j.cmd.String()
}

type SetVarsCommand struct {
	Assigns []AssignDef
}

var _ Command = (*SetVarsCommand)(nil)

// The exit code is that of the last command substitution, if there is one.
func (d *SetVarsCommand) StartJob(sh *Shell, std StdStreams) RunningJob {
	sh.substitutionExitCode = 0
	for _, varDef := range d.Assigns {
		val, err := varDef.Val.Value(sh, std)
		if err != nil {
			return failedJob(std, 1, err)
		}
		sh.SetVar(varDef.Name, val)
	}
	return &ImmediateRunningJob{
		name:    "setvars",
		outcome: JobOutcome{ExitCode: sh.substitutionExitCode},
	}
}

const (
	RM_Read int = iota
	RM_Truncate
	RM_Append
	RM_ReadWrite
)

type RedirectCommand struct {
	FD          int      // File descriptor to redirect
	Replacement ValueDef // Replacement (file name or fd)
	Mode        int      // Mode to open file in
	Cmd         Command  // Command to run
	Ref         bool     // True if expecting an fd
}

var _ Command = (*RedirectCommand)(nil)

func (d *RedirectCommand) StartJob(sh *Shell, std StdStreams) RunningJob {
	repl, err := d.Replacement.Value(sh, std)
	if err != nil {
		return failedJob(std, 1, err)
	}
	var f *os.File
	if d.Ref {
		var ok bool
		switch repl {
		case "0":
			f, ok = std.In.(*os.File)
		case "1":
			f, ok = std.Out.(*os.File)
		case "2":
			f, ok = std.Err.(*os.File)
		default:
			return failedJob(std, 1, errors.New("fd must be 0, 1, 2 for now"))
		}
		if !ok {
			return failedJob(std, 1, fmt.Errorf("fd%s is not a file", repl))
		}
	} else {
		path := sh.ResolvePath(repl)
		switch d.Mode {
		case RM_Read:
			f, err = os.Open(path)
		case RM_Truncate:
			f, err = os.Create(path)
		case RM_Append:
			f, err = os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0666)
		case RM_ReadWrite:
			f, err = os.OpenFile(path, os.O_CREATE|os.O_APPEND, 0666)
		}
		if err != nil {
			return failedJob(std, 1, fmt.Errorf("%s: %w", repl, withoutPath(err)))
		}
	}
	switch d.FD {
	case 0: // stdin
		std.In = f
	case 1:
		std.Out = f
	case 2:
		std.Err = f
	}
	job := d.Cmd.StartJob(sh, std)
	if d.Ref {
		// We don't want to close the file
		return job
	}
	return &RedirectJob{
		job:  job,
		file: f,
	}
}

type RedirectJob struct {
	job  RunningJob
	file *os.File
}

var _ RunningJob = (*RedirectJob)(nil)

func (c *RedirectJob) Wait() JobOutcome {
	defer c.file.Close()
	return c.job.Wait()
}

func (c *RedirectJob) Signal(sig os.Signal) {
	c.job.Signal(sig)
}

func (c *RedirectJob) String() string {
	return c.job.String()
}

//
// Command Pipeline
//

type PipelineCommand struct {
	Left, Right Command
}

var _ Command = (*PipelineCommand)(nil)

// Both sides run at the same time, so each one has its own subshell.
func (d *PipelineCommand) StartJob(sh *Shell, std StdStreams) RunningJob {
	r, w, err := os.Pipe()
	if err != nil {
		return failedJob(std, 1, err)
	}
	leftStd, rightStd := std, std
	leftStd.Out = w
	rightStd.In = r
	job := &PipelineJob{
		left:     startSubshell(d.Left, sh, leftStd),
		right:    startSubshell(d.Right, sh, rightStd),
		pipeR:    r,
		leftDone: make(chan struct{}),
	}
	go func() {
		// The left side may start more commands until it is done, so its end
		// of the pipe can't be closed before.
		// TODO: do something with the outcome (ala bash set -o pipefail)
		job.left.Wait()
		w.Close()
		close(job.leftDone)
	}()
	return job
}

type PipelineJob struct {
	left, right RunningJob
	pipeR       *os.File
	leftDone    chan struct{}
}

var _ RunningJob = (*PipelineJob)(nil)

func (p *PipelineJob) Wait() JobOutcome {
	res := p.right.Wait()
	// If the left side is still writing, this stops it.
	p.pipeR.Close()
	<-p.leftDone
	return res
}

func (p *PipelineJob) Signal(sig os.Signal) {
	p.left.Signal(sig)
	p.right.Signal(sig)
}

func (p *PipelineJob) String() string {
	return fmt.Sprintf("%s | %s", p.left, p.right)
}

//
// Command List
//

type SeqType uint8

const (
	UncondSeq SeqType = iota
	AndSeq
	OrSeq
)

type CommandSequence struct {
	Left, Right Command
	SeqType     SeqType
}

var _ Command = (*CommandSequence)(nil)

func (d *CommandSequence) StartJob(sh *Shell, std StdStreams) RunningJob {
	return startSequence(func() JobOutcome {
		res := sh.run(d.Left, std)
		if sh.ShouldStop() {
			return res
		}
		switch d.SeqType {
		case UncondSeq:
			return sh.run(d.Right, std)
		case AndSeq:
			if res.Success() {
				return sh.run(d.Right, std)
			}
		case OrSeq:
			if !res.Success() {
				return sh.run(d.Right, std)
			}
		default:
			panic("bug!")
		}
		return res
	})
}

// JobSequence is a job that runs other commands one after another.
type JobSequence struct {
	resCh chan JobOutcome
}

var _ RunningJob = (*JobSequence)(nil)

func startSequence(run func() JobOutcome) *JobSequence {
	resCh := make(chan JobOutcome)
	go func() {
		resCh <- run()
	}()
	return &JobSequence{resCh: resCh}
}

func (s *JobSequence) Wait() JobOutcome {
	return <-s.resCh
}

func (s *JobSequence) Signal(sig os.Signal) {
	// TODO
}

func (s *JobSequence) String() string {
	return "seqcmd"
}

//
// Background Command
//

type BackgroundCommand struct {
	Cmd Command
}

var _ Command = (*BackgroundCommand)(nil)

// The shell carries on while the command runs, so it has its own subshell.
func (d *BackgroundCommand) StartJob(sh *Shell, std StdStreams) RunningJob {
	job := startSubshell(d.Cmd, sh, std)
	// job := sh.StartJob(c)
	go func() {
		job.Wait()
		// sh.StopJob(job)
	}()
	return &BackgroundJob{job: job}
}

type BackgroundJob struct {
	job RunningJob
}

var _ RunningJob = (*BackgroundJob)(nil)

func (c *BackgroundJob) Wait() JobOutcome {
	return JobOutcome{}
}

func (c *BackgroundJob) Signal(sig os.Signal) {
	c.job.Signal(sig)
}

func (c *BackgroundJob) String() string {
	return ""
}

//
// Subshell
//

type SubshellCommand struct {
	Body Command
}

var _ Command = (*SubshellCommand)(nil)

func (d *SubshellCommand) StartJob(sh *Shell, std StdStreams) RunningJob {
	return startSubshell(d.Body, sh, std)
}

func startSubshell(cmd Command, sh *Shell, std StdStreams) RunningJob {
	subshell := sh.Subshell()
	return &SubshellJob{
		subshell: subshell,
		job:      cmd.StartJob(subshell, std),
	}
}

type SubshellJob struct {
	subshell *Shell
	job      RunningJob
}

var _ RunningJob = &SubshellJob{}

func (c *SubshellJob) Wait() JobOutcome {
	res := c.job.Wait()
	if c.subshell.Exited() {
		return JobOutcome{ExitCode: c.subshell.ExitCode()}
	}
	return res
}

func (c *SubshellJob) Signal(sig os.Signal) {
	c.job.Signal(sig)
}

func (c *SubshellJob) String() string {
	return "subshell"
}

type IfCommand struct {
	Condition  Command
	Then, Else Command
}

var _ Command = (*IfCommand)(nil)

func (c *IfCommand) StartJob(sh *Shell, std StdStreams) RunningJob {
	return startSequence(func() JobOutcome {
		res := sh.run(c.Condition, std)
		switch {
		case sh.ShouldStop():
			return res
		case res.Success():
			return sh.run(c.Then, std)
		case c.Else != nil:
			return sh.run(c.Else, std)
		default:
			return JobOutcome{}
		}
	})
}

type WhileCommand struct {
	Condition Command
	Body      Command
}

var _ Command = (*WhileCommand)(nil)

func (c *WhileCommand) StartJob(sh *Shell, std StdStreams) RunningJob {
	return startSequence(func() JobOutcome {
		var res JobOutcome
		for !sh.ShouldStop() {
			cond := sh.run(c.Condition, std)
			if sh.ShouldStop() {
				return cond
			}
			if !cond.Success() {
				break
			}
			res = sh.run(c.Body, std)
		}
		return res
	})
}

type FunctionDefCommand struct {
	Name ValueDef
	Body Command
}

var _ Command = (*FunctionDefCommand)(nil)

func (c *FunctionDefCommand) StartJob(sh *Shell, std StdStreams) RunningJob {
	name, err := c.Name.Value(sh, std)
	if err != nil {
		return failedJob(std, 1, err)
	}
	sh.SetFunction(name, c.Body)
	return &ImmediateRunningJob{name: "define function"}
}

func CallFunction(sh *Shell, std StdStreams, f Command, fname string, args []string) RunningJob {
	return startSequence(func() JobOutcome {
		sh.PushFrame(fname, args)
		res := sh.run(f, std)
		if code, returned := sh.PopFrame(); returned {
			return JobOutcome{ExitCode: code}
		}
		return res
	})
}

//
// Bultins
//

type ImmediateRunningJob struct {
	name    string
	outcome JobOutcome
}

var _ RunningJob = &ImmediateRunningJob{}

func (b *ImmediateRunningJob) Wait() JobOutcome {
	return b.outcome
}

func (b *ImmediateRunningJob) Signal(sig os.Signal) {
	// TODO
}

func (b *ImmediateRunningJob) String() string {
	return b.name
}

type SetVarsCmd struct {
	ImmediateRunningJob
	items []struct{ key, value string }
	shell *Shell
}

func (a *SetVarsCmd) Add(key, value string) {
	a.items = append(a.items, struct {
		key   string
		value string
	}{key, value})
}

func (a *SetVarsCmd) Start() error {
	for _, item := range a.items {
		a.shell.SetVar(item.key, item.value)
	}
	return nil
}

type AggregateError struct {
	err1, err2 error
}

func (e AggregateError) Error() string {
	return fmt.Sprintf("%s; %s", e.err1, e.err2)
}

func AggregateErrors(err1, err2 error) error {
	if err1 == nil {
		return err2
	}
	if err2 == nil {
		return err1
	}
	return AggregateErrors(err1, err2)
}
