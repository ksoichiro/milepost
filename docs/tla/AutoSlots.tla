------------------------------ MODULE AutoSlots ------------------------------
\* Slot allocation of auto start and auto resume. Follows
\* internal/autostart/scheduler.go (Tick), internal/autoresume/resumer.go
\* (Tick, resume), internal/store/agent_resume.go (TakeAgentResume,
\* DueAgentResumes) and internal/store/agent.go (WorkingAgentSessions).
\* See docs/tla/README.md for what is and is not modelled.
EXTENDS Naturals, FiniteSets

CONSTANTS Sessions,   \* task sessions, one per task
          MaxWorking, \* auto start's "at most N agents working"
          MaxCount,   \* the resumer's MaxInARow
          Manual,     \* TRUE: the owner may message an idle session
          UseLock     \* TRUE: both loops hold the shared slot mutex per tick

\* state: "new" is a task without a session, "idle" a session waiting for the
\* owner or for its resume, "working" is starting or running.
\* resume: "none", "far" (reset more than the margin away), "soon" (within the
\* margin, a reservation for auto start) or "due" (the resumer may take it).
VARIABLES state, resume, count,
          mutex,    \* "none", "start" or "resume": the slot mutex holder
          sPc,      \* auto start tick: "idle", or "go" once it decided to start
          rPc,      \* resumer tick: "idle" or "run"
          rQueue,   \* due sessions the running resumer tick has not handled
          rWorking, \* the working count the resumer tick counts with
          rClaimed  \* a session claimed (TakeAgentResume) but not yet sent to
vars == <<state, resume, count, mutex, sPc, rPc, rQueue, rWorking, rClaimed>>

Working == Cardinality({s \in Sessions : state[s] = "working"})
\* DueAgentResumes(now + margin) is what auto start reserves slots for.
Reserved == Cardinality({s \in Sessions : resume[s] \in {"soon", "due"}})
None == "none"

TypeOK ==
    /\ state \in [Sessions -> {"new", "idle", "working", "finished"}]
    /\ resume \in [Sessions -> {"none", "far", "soon", "due"}]
    /\ count \in [Sessions -> 0..MaxCount]
    /\ mutex \in {"none", "start", "resume"}
    /\ sPc \in {"idle", "go"} /\ rPc \in {"idle", "run"}
    /\ rQueue \subseteq Sessions
    /\ rWorking \in 0..Cardinality(Sessions)
    /\ rClaimed \in Sessions \cup {None}

Init ==
    /\ state = [s \in Sessions |-> "new"]
    /\ resume = [s \in Sessions |-> "none"]
    /\ count = [s \in Sessions |-> 0]
    /\ mutex = "none" /\ sPc = "idle" /\ rPc = "idle"
    /\ rQueue = {} /\ rWorking = 0 /\ rClaimed = None

CanLock == ~UseLock \/ mutex = "none"
Lock(who) == mutex' = IF UseLock THEN who ELSE mutex
Unlock == mutex' = IF UseLock THEN "none" ELSE mutex

\* ---- what happens to a session outside the two loops ----------------------

\* A turn ends without an error: the resume is cleared and the count starts
\* over (design 4.2). The session waits for the owner.
TurnOk(s) ==
    /\ state[s] = "working"
    /\ state' = [state EXCEPT ![s] = "idle"]
    /\ resume' = [resume EXCEPT ![s] = "none"]
    /\ count' = [count EXCEPT ![s] = 0]
    /\ UNCHANGED <<mutex, sPc, rPc, rQueue, rWorking, rClaimed>>

\* A turn ends on the usage limit: a resume time is set (4.1). A reset time in
\* the past gives now plus the margin, so "soon" is the nearest stage.
TurnLimit(s, stage) ==
    /\ state[s] = "working"
    /\ state' = [state EXCEPT ![s] = "idle"]
    /\ resume' = [resume EXCEPT ![s] = stage]
    /\ UNCHANGED <<count, mutex, sPc, rPc, rQueue, rWorking, rClaimed>>

\* The owner finishes the session (merge and finish). No resume stays pending
\* (4.2). Only the owner finishes a session, so it needs Manual.
Finish(s) ==
    /\ Manual
    /\ state[s] \in {"working", "idle"}
    /\ state' = [state EXCEPT ![s] = "finished"]
    /\ resume' = [resume EXCEPT ![s] = "none"]
    /\ UNCHANGED <<count, mutex, sPc, rPc, rQueue, rWorking, rClaimed>>

\* The clock brings a reset time closer.
Clock(s) ==
    /\ resume[s] \in {"far", "soon"}
    /\ resume' = [resume EXCEPT ![s] = IF @ = "far" THEN "soon" ELSE "due"]
    /\ UNCHANGED <<state, count, mutex, sPc, rPc, rQueue, rWorking, rClaimed>>

\* The owner messages an idle session: it works, the resume is cleared and the
\* count is kept (4.2). The owner is not bound by MaxWorking.
OwnerMessage(s) ==
    /\ Manual
    /\ state[s] = "idle"
    /\ state' = [state EXCEPT ![s] = "working"]
    /\ resume' = [resume EXCEPT ![s] = "none"]
    /\ UNCHANGED <<count, mutex, sPc, rPc, rQueue, rWorking, rClaimed>>

\* ---- auto start tick ------------------------------------------------------
\* The tick reads the counts, later starts one session. Other things can happen
\* in between, which is why the mutex matters.

StartDecide ==
    /\ sPc = "idle" /\ CanLock
    /\ Working + Reserved < MaxWorking
    /\ sPc' = "go" /\ Lock("start")
    /\ UNCHANGED <<state, resume, count, rPc, rQueue, rWorking, rClaimed>>

StartDo(s) ==
    /\ sPc = "go" /\ state[s] = "new"
    /\ state' = [state EXCEPT ![s] = "working"]
    /\ sPc' = "idle" /\ Unlock
    /\ UNCHANGED <<resume, count, rPc, rQueue, rWorking, rClaimed>>

\* The start can also end without a session (no candidate, failed start).
StartAbort ==
    /\ sPc = "go"
    /\ sPc' = "idle" /\ Unlock
    /\ UNCHANGED <<state, resume, count, rPc, rQueue, rWorking, rClaimed>>

\* ---- auto resume tick -----------------------------------------------------

ResumeBegin ==
    /\ rPc = "idle" /\ CanLock
    /\ \E s \in Sessions : resume[s] = "due"
    /\ rQueue' = {s \in Sessions : resume[s] = "due"}
    /\ rWorking' = Working
    /\ rPc' = "run" /\ Lock("resume")
    /\ UNCHANGED <<state, resume, count, sPc, rClaimed>>

\* No free slot: the session keeps its resume time for a later tick.
ResumeSkip(s) ==
    /\ rPc = "run" /\ rClaimed = None /\ s \in rQueue
    /\ rWorking >= MaxWorking
    /\ rQueue' = rQueue \ {s}
    /\ UNCHANGED <<state, resume, count, mutex, sPc, rPc, rWorking, rClaimed>>

\* TakeAgentResume, one transaction.
ResumeTake(s) ==
    /\ rPc = "run" /\ rClaimed = None /\ s \in rQueue
    /\ rWorking < MaxWorking
    /\ rQueue' = rQueue \ {s}
    /\ IF resume[s] # "due"
         THEN UNCHANGED <<resume, count, rClaimed>>
       ELSE IF state[s] # "idle"
         THEN /\ resume' = [resume EXCEPT ![s] = "none"]
              /\ UNCHANGED <<count, rClaimed>>
       ELSE IF count[s] >= MaxCount
         THEN /\ resume' = [resume EXCEPT ![s] = "none"]
              /\ count' = [count EXCEPT ![s] = 0]
              /\ UNCHANGED rClaimed
       ELSE /\ resume' = [resume EXCEPT ![s] = "none"]
            /\ count' = [count EXCEPT ![s] = @ + 1]
            /\ rClaimed' = s
    /\ UNCHANGED <<state, mutex, sPc, rPc, rWorking>>

\* Manager.SendAutoResume: the message reaches the session, which then works. Its
\* owner "user" event also clears a resume time set meanwhile (design 4.2). A
\* session the owner finished after the claim is refused (ErrFinishedNotResumed)
\* and stays finished: the resumer only drops its claim.
ResumeSend ==
    /\ rClaimed # None
    /\ IF state[rClaimed] = "finished"
         THEN /\ rClaimed' = None
              /\ UNCHANGED <<state, resume, rWorking>>
         ELSE /\ state' = [state EXCEPT ![rClaimed] = "working"]
              /\ resume' = [resume EXCEPT ![rClaimed] = "none"]
              /\ rClaimed' = None /\ rWorking' = rWorking + 1
    /\ UNCHANGED <<count, mutex, sPc, rPc, rQueue>>

ResumeEnd ==
    /\ rPc = "run" /\ rQueue = {} /\ rClaimed = None
    /\ rPc' = "idle" /\ Unlock
    /\ UNCHANGED <<state, resume, count, sPc, rQueue, rWorking, rClaimed>>

\* Every session finished and nothing else can move: stay there.
Quiescent == UNCHANGED vars

Next ==
    \/ \E s \in Sessions : TurnOk(s) \/ Finish(s) \/ Clock(s) \/ OwnerMessage(s)
                           \/ StartDo(s) \/ ResumeSkip(s) \/ ResumeTake(s)
                           \/ \E st \in {"far", "soon"} : TurnLimit(s, st)
    \/ StartDecide \/ StartAbort \/ ResumeBegin \/ ResumeSend \/ ResumeEnd
    \/ Quiescent

Spec == Init /\ [][Next]_vars
FairSpec == Spec
    \* One WF per action: a disjunction would count a step of any of its parts.
    /\ \A s \in Sessions : /\ WF_vars(ResumeSkip(s)) /\ WF_vars(ResumeTake(s))
                           /\ WF_vars(TurnOk(s)) /\ WF_vars(Clock(s))
    \* Strong fairness: auto start takes and drops the mutex all the time, so
    \* ResumeBegin is not enabled continuously. Go's sync.Mutex stops a waiter
    \* from starving for long (starvation mode), which this stands for.
    /\ SF_vars(ResumeBegin) /\ WF_vars(ResumeSend) /\ WF_vars(ResumeEnd)
    /\ WF_vars(StartAbort)

\* ---- properties ------------------------------------------------------------

\* The auto loops never push the working count over the limit. The owner can
\* (OwnerMessage), so this is checked with Manual = FALSE.
WorkingBounded == Working <= MaxWorking

\* A session with a pending resume is waiting, not working (4.2, 4.5).
PendingMeansIdle == \A s \in Sessions : resume[s] # "none" => state[s] = "idle"

\* A claimed session is the one the resumer is about to message.
ClaimedIsIdleOrWorking ==
    rClaimed # None => state[rClaimed] \in {"idle", "working"}

\* The resumer holds the mutex for exactly the duration of its tick.
LockMatchesTick ==
    UseLock => /\ (mutex = "start") = (sPc = "go")
               /\ (mutex = "resume") = (rPc = "run")

FinishedStaysFinished == [][\A s \in Sessions :
    state[s] = "finished" => state'[s] = "finished"]_vars

\* A due resume is eventually taken, dropped or cancelled.
DueIsHandled == \A s \in Sessions : resume[s] = "due" ~> resume[s] # "due"
=============================================================================
