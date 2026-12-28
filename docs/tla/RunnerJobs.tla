------------------------------ MODULE RunnerJobs ------------------------------
\* One job of the runner queue: claim, renew, expire, report, cancel and
\* restart. Follows internal/store/runner_job.go (ClaimRunnerJobs,
\* HeartbeatRunner, SweepRunnerJobs, ReportRunnerJob, CancelRunnerJob,
\* GraceRunners) and internal/runner/worker/worker.go.
\* See docs/tla/README.md for what is and is not modelled.
EXTENDS Naturals, FiniteSets

CONSTANTS Runners,
          Repeatable, \* TRUE: the job only reads, so it may run again
          MaxLosses,  \* maxRunnerLosses
          MaxBack,    \* how often runners hand the job back, to keep this finite
          Takeover,   \* TRUE: a second process may take a runner over
          UseToken,   \* TRUE: a report counts only for the current claim
          ClearLost   \* TRUE: a late result ends the wait for a late result

\* A lease has two units of time left when it is new and is over at zero.
Term == 2
Claims == 1..(MaxLosses + MaxBack)
NoClaim == 0

VARIABLES
    \* the server's row
    state, claim, lost, losses, canceling, lease,
    serverUp,
    \* the runners. A claim is made once, so what a runner does for the job is
    \* kept per claim. phase: "none" is not made yet, "reply" is on its way to
    \* the runner, "running", "ended" waits for its report to be answered (the
    \* result is on disk) and "gone" is forgotten.
    up, owner, phase, outcome,
    left,     \* the runner's own view of the time left, 0 once the work ended
    sent,     \* claims with a report on the network, which may arrive again
    \* what the properties look at
    begun, accepted, backs
vars == <<state, claim, lost, losses, canceling, lease, serverUp, up, owner,
          phase, outcome, left, sent, begun, accepted, backs>>
row == <<state, claim, lost, losses, canceling, lease>>
runnerSide == <<up, owner, phase, outcome, left, sent, begun, backs>>

TypeOK ==
    /\ state \in {"waiting", "running", "succeeded", "failed", "canceled"}
    /\ claim \in Claims \cup {NoClaim}
    /\ lost \in BOOLEAN /\ losses \in 0..MaxLosses /\ canceling \in BOOLEAN
    /\ lease \in 0..Term /\ serverUp \in BOOLEAN
    /\ up \in [Runners -> BOOLEAN]
    /\ owner \in [Claims -> Runners \cup {"nobody"}]
    /\ phase \in [Claims -> {"none", "reply", "running", "ended", "gone"}]
    /\ outcome \in [Claims -> {"none", "success", "failure", "back", "canceled"}]
    /\ left \in [Claims -> 0..Term]
    /\ sent \subseteq Claims /\ begun \subseteq Claims
    /\ accepted \in 0..2 /\ backs \in 0..MaxBack

Init ==
    /\ state = "waiting" /\ claim = NoClaim /\ lost = FALSE /\ losses = 0
    /\ canceling = FALSE /\ lease = 0 /\ serverUp = TRUE
    /\ up = [r \in Runners |-> FALSE]
    /\ owner = [c \in Claims |-> "nobody"]
    /\ phase = [c \in Claims |-> "none"]
    /\ outcome = [c \in Claims |-> "none"]
    /\ left = [c \in Claims |-> 0]
    /\ sent = {} /\ begun = {} /\ accepted = 0 /\ backs = 0

Final == state \in {"succeeded", "failed", "canceled"}
Made == {c \in Claims : phase[c] # "none"}
UpFor(c) == owner[c] \in Runners /\ up[owner[c]]

\* ---- the server -----------------------------------------------------------

\* loseRunnerJobTx: the runner of a running job is gone.
Lose ==
    /\ UNCHANGED <<claim, canceling>>
    /\ lease' = 0
    /\ IF canceling
         THEN state' = "canceled" /\ UNCHANGED <<lost, losses>>
       ELSE IF ~Repeatable
         THEN state' = "failed" /\ lost' = TRUE /\ UNCHANGED losses
       ELSE /\ losses' = losses + 1 /\ UNCHANGED lost
            /\ state' = IF losses + 1 >= MaxLosses THEN "failed" ELSE "waiting"

\* SweepRunnerJobs.
Expire ==
    /\ serverUp /\ state = "running" /\ lease = 0
    /\ Lose
    /\ UNCHANGED <<serverUp, accepted, runnerSide>>

\* ReportRunnerJob for the report of claim c.
Handle(c) ==
    LET current == state = "running" /\ (c = claim \/ ~UseToken)
        late == state = "failed" /\ lost /\ (c = claim \/ ~UseToken)
    IN
    IF ~current /\ ~late
      THEN UNCHANGED <<row, accepted>>
    ELSE IF current /\ ~canceling /\ outcome[c] = "back"
      THEN /\ state' = "waiting" /\ lease' = 0
           /\ UNCHANGED <<claim, lost, losses, canceling, accepted>>
    ELSE /\ state' = IF canceling THEN "canceled"
                     ELSE IF outcome[c] = "success" THEN "succeeded" ELSE "failed"
         /\ lost' = IF ClearLost THEN FALSE ELSE lost
         \* Counted up to two, which is already one too many.
         /\ accepted' = IF accepted < 2 THEN accepted + 1 ELSE 2
         /\ lease' = 0
         /\ UNCHANGED <<claim, losses, canceling>>

\* CancelRunnerJob.
Cancel ==
    /\ serverUp
    /\ \/ state = "waiting" /\ state' = "canceled" /\ UNCHANGED canceling
       \/ state = "running" /\ Repeatable /\ canceling' = TRUE /\ UNCHANGED state
    /\ UNCHANGED <<claim, lost, losses, lease, serverUp, accepted, runnerSide>>

ServerStop ==
    /\ serverUp /\ serverUp' = FALSE
    /\ UNCHANGED <<row, accepted, runnerSide>>

\* RecoverRunnerJobs: a lease that was good when the server stopped gets a full
\* term. The server's clock does not run while it is away, see Tick.
ServerStart ==
    /\ ~serverUp /\ serverUp' = TRUE
    /\ lease' = IF state = "running" /\ lease > 0 THEN Term ELSE lease
    /\ UNCHANGED <<state, claim, lost, losses, canceling, accepted, runnerSide>>

\* ---- time -----------------------------------------------------------------

Tick ==
    /\ \/ serverUp /\ lease > 0
       \/ \E c \in Claims : left[c] > 0
    /\ lease' = IF serverUp /\ lease > 0 THEN lease - 1 ELSE lease
    /\ left' = [c \in Claims |-> IF left[c] > 0 THEN left[c] - 1 ELSE 0]
    /\ UNCHANGED <<state, claim, lost, losses, canceling, serverUp, accepted,
                   up, owner, phase, outcome, sent, begun, backs>>

\* ---- the runners ----------------------------------------------------------

\* The server hands the job out. Its answer is on its way.
Claim(r) ==
    LET c == Cardinality(Made) + 1 IN
    /\ serverUp /\ up[r] /\ state = "waiting"
    /\ c \in Claims
    /\ state' = "running" /\ claim' = c /\ lease' = Term
    /\ owner' = [owner EXCEPT ![c] = r]
    /\ phase' = [phase EXCEPT ![c] = "reply"]
    /\ left' = [left EXCEPT ![c] = Term]
    /\ UNCHANGED <<lost, losses, canceling, serverUp, accepted, up, outcome,
                   sent, begun, backs>>

Begin(c) ==
    /\ phase[c] = "reply" /\ UpFor(c) /\ left[c] > 0
    /\ phase' = [phase EXCEPT ![c] = "running"]
    /\ begun' = begun \cup {c}
    /\ UNCHANGED <<row, serverUp, accepted, up, owner, outcome, left, sent, backs>>

Drop(c) ==
    /\ phase' = [phase EXCEPT ![c] = "gone"]
    /\ left' = [left EXCEPT ![c] = 0]
    /\ UNCHANGED <<row, serverUp, accepted, up, owner, outcome, sent, begun, backs>>

ReplyLost(c) == phase[c] = "reply" /\ Drop(c)

End(c, how) ==
    /\ phase' = [phase EXCEPT ![c] = "ended"]
    /\ outcome' = [outcome EXCEPT ![c] = how]
    /\ left' = [left EXCEPT ![c] = 0]
    /\ UNCHANGED <<row, serverUp, accepted, up, owner, sent, begun>>

Finish(c) ==
    /\ phase[c] = "running" /\ UpFor(c)
    /\ \E how \in {"success", "failure"} : End(c, how)
    /\ UNCHANGED backs

\* An orderly stop. A job that has not begun goes back whatever its kind, and
\* one that only reads goes back at any time.
HandBack(c) ==
    /\ backs < MaxBack /\ UpFor(c)
    /\ phase[c] = "reply" \/ (phase[c] = "running" /\ Repeatable)
    /\ End(c, "back")
    /\ backs' = backs + 1

\* A heartbeat with this claim. When the answer is lost only the server's lease
\* is new, so the runner's view is never later than the server's.
Renew(c, answered) ==
    /\ serverUp /\ UpFor(c) /\ phase[c] \in {"running", "ended"}
    /\ state = "running" /\ claim = c /\ ~canceling
    /\ lease' = Term
    /\ left' = IF answered /\ phase[c] = "running" THEN [left EXCEPT ![c] = Term] ELSE left
    /\ UNCHANGED <<state, claim, lost, losses, canceling, serverUp, accepted,
                   up, owner, phase, outcome, sent, begun, backs>>

\* The runner hears that the owner canceled the job.
HearCancel(c) ==
    /\ serverUp /\ phase[c] = "running" /\ UpFor(c)
    /\ state = "running" /\ claim = c /\ canceling
    /\ End(c, "canceled")
    /\ UNCHANGED backs

\* A heartbeat answer that names the job as lost. Work that changes something
\* goes on until its lease ends, since the server takes its late result.
HearLost(c) ==
    /\ serverUp /\ Repeatable /\ phase[c] = "running" /\ UpFor(c)
    /\ state # "running" \/ claim # c
    /\ Drop(c)

\* watchLeases: the runner stops work it may no longer do. A job that only reads
\* is handed back, or dropped here when MaxBack is used up.
LeaseEnds(c) ==
    /\ phase[c] = "running" /\ UpFor(c) /\ left[c] = 0
    /\ IF ~Repeatable THEN End(c, "failure") /\ UNCHANGED backs
       ELSE IF backs < MaxBack THEN End(c, "back") /\ backs' = backs + 1
       ELSE Drop(c)

\* A report that waits on disk. It is sent again until an answer arrives. A
\* runner that is down does this too: that is the start of its next process,
\* which delivers old results before RunnerStart.
Deliver(c, answered) ==
    /\ serverUp /\ phase[c] = "ended"
    /\ Handle(c)
    /\ sent' = sent \cup {c}
    /\ phase' = IF answered THEN [phase EXCEPT ![c] = "gone"] ELSE phase
    /\ UNCHANGED <<serverUp, up, owner, outcome, left, begun, backs>>

\* The network delivers a report again.
Again(c) ==
    /\ serverUp /\ c \in sent
    /\ Handle(c)
    /\ UNCHANGED <<serverUp, runnerSide>>

\* The process is killed. Results on disk stay.
Kill(r) ==
    /\ up[r] /\ up' = [up EXCEPT ![r] = FALSE]
    /\ phase' = [c \in Claims |->
         IF owner[c] = r /\ phase[c] \in {"reply", "running"} THEN "gone" ELSE phase[c]]
    /\ left' = [c \in Claims |-> IF owner[c] = r THEN 0 ELSE left[c]]
    /\ UNCHANGED <<row, serverUp, accepted, owner, outcome, sent, begun, backs>>

\* The first heartbeat of a process ends the claims of the one before it.
EndClaimsOf(r) ==
    IF state = "running" /\ owner[claim] = r THEN Lose ELSE UNCHANGED row

RunnerStart(r) ==
    /\ serverUp /\ ~up[r]
    /\ \A c \in Claims : owner[c] = r => phase[c] # "ended"
    /\ up' = [up EXCEPT ![r] = TRUE]
    /\ EndClaimsOf(r)
    /\ UNCHANGED <<serverUp, accepted, owner, phase, outcome, left, sent, begun, backs>>

\* A second process with the same token. The first one works on until it hears.
TakeOver(r) ==
    /\ Takeover /\ serverUp /\ up[r]
    /\ EndClaimsOf(r)
    /\ UNCHANGED <<serverUp, accepted, runnerSide>>

Next ==
    \/ Expire \/ Cancel \/ ServerStop \/ ServerStart \/ Tick
    \/ \E r \in Runners : Claim(r) \/ Kill(r) \/ RunnerStart(r) \/ TakeOver(r)
    \/ \E c \in Claims :
         \/ Begin(c) \/ ReplyLost(c) \/ Finish(c) \/ HandBack(c)
         \/ HearCancel(c) \/ HearLost(c) \/ LeaseEnds(c) \/ Again(c)
         \/ \E answered \in BOOLEAN : Renew(c, answered) \/ Deliver(c, answered)
    \/ UNCHANGED vars

Spec == Init /\ [][Next]_vars
\* Nothing forces a runner or the server to start, stay up or be reachable. A
\* runner that is up asks for jobs, comes to an end with them and reports.
FairSpec == Spec
    /\ WF_vars(Expire) /\ WF_vars(Tick)
    /\ \A r \in Runners : WF_vars(Claim(r))
    /\ \A c \in Claims :
         /\ WF_vars(Begin(c)) /\ WF_vars(Finish(c)) /\ WF_vars(LeaseEnds(c))
         /\ WF_vars(UpFor(c) /\ Deliver(c, TRUE))

\* ---- properties -------------------------------------------------------------

AtMostOneResult == accepted <= 1

\* A job that changes something is never started twice.
OneShotBeginsOnce == ~Repeatable => Cardinality(begun) <= 1

\* A runner that believes its lease does not work next to another one. A second
\* process of the same runner may, for as long as the first has not heard of it.
AloneWhileLeased ==
    ~Takeover => Cardinality({c \in Claims : phase[c] = "running" /\ left[c] > 0}) <= 1

\* An end is final, but for the late result of a job that was given up.
EndsOnce == [][Final => \/ state' = state
                        \/ state = "failed" /\ lost /\ ~lost']_vars

\* Only a job that changes something waits for a late result.
LostMeansFailed == lost => state = "failed" /\ ~Repeatable

StaysOnline == \E r \in Runners : <>[](serverUp /\ up[r])
WaitingIsClaimed == StaysOnline => (state = "waiting" ~> state # "waiting")
JobEnds == StaysOnline => <>Final
=============================================================================
