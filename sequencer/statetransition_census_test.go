package sequencer

import (
	"errors"
	"math/big"
	"testing"

	qt "github.com/frankban/quicktest"
	"github.com/vocdoni/davinci-node/internal/testutil"
	"github.com/vocdoni/davinci-node/storage"
	"github.com/vocdoni/davinci-node/types"
	"github.com/vocdoni/davinci-node/web3"
)

// TestProcessPendingTransitions_AllCensusProofsValid verifies that when all
// census proofs pass validation, no extra batch is re-enqueued by the
// pre-validation step (i.e. the original batch is not spuriously re-pushed).
func TestProcessPendingTransitions_AllCensusProofsValid(t *testing.T) {
	c := qt.New(t)
	stg := newTestSequencerStorage(t)
	defer stg.Close()

	processID := testutil.RandomProcessID()
	ensureSequencerTestProcess(t, stg, processID)

	voteID1 := testutil.RandomVoteID()
	voteID2 := testutil.RandomVoteID()

	batch := &storage.AggregatorBallotBatch{
		ProcessID: processID,
		Ballots: []*storage.AggregatorBallot{
			{VoteID: voteID1, Address: big.NewInt(1), Weight: big.NewInt(1)},
			{VoteID: voteID2, Address: big.NewInt(2), Weight: big.NewInt(1)},
		},
	}
	c.Assert(stg.PushAggregatorBatch(batch), qt.IsNil)

	seq := &Sequencer{
		stg: stg,
		contractsResolver: &testContractsResolver{
			contractsByProcess: map[types.ProcessID]*web3.Contracts{processID: {}},
		},
		processIDs: NewProcessIDMap(),
		// censusProofValidator does not yet exist on Sequencer — this is the TDD failing field.
		censusProofValidator: func(pid types.ProcessID, ballot *storage.AggregatorBallot) error {
			return nil // all proofs valid
		},
	}
	c.Assert(seq.processIDs.Add(processID), qt.IsTrue)

	seq.processPendingTransitions()

	// The original batch was consumed by processPendingTransitions.
	// The pre-validation step must NOT have re-enqueued a new batch for these
	// votes (no spurious re-push). The queue must be empty.
	_, _, err := stg.NextAggregatorBatch(processID)
	c.Assert(errors.Is(err, storage.ErrNoMoreElements), qt.IsTrue,
		qt.Commentf("expected no re-enqueued batch when all census proofs pass"))

	// Neither vote should have been marked with VoteIDStatusError by the
	// pre-validation step.
	for _, vid := range []types.VoteID{voteID1, voteID2} {
		status, err := stg.VoteIDStatus(processID, vid)
		if err == nil {
			c.Assert(status, qt.Not(qt.Equals), storage.VoteIDStatusError,
				qt.Commentf("valid-proof vote must not be in error state"))
		}
		// ErrNotFound is acceptable: the vote was never explicitly tracked.
	}
}

// TestProcessPendingTransitions_OneProofFails_VoteIsRequeued verifies that when
// one ballot's census proof fails validation, that ballot alone is re-enqueued
// and is not marked as VoteIDStatusError, while the remaining ballot proceeds.
func TestProcessPendingTransitions_OneProofFails_VoteIsRequeued(t *testing.T) {
	c := qt.New(t)
	stg := newTestSequencerStorage(t)
	defer stg.Close()

	processID := testutil.RandomProcessID()
	ensureSequencerTestProcess(t, stg, processID)

	voteID1 := testutil.RandomVoteID()
	voteID2 := testutil.RandomVoteID()

	batch := &storage.AggregatorBallotBatch{
		ProcessID: processID,
		Ballots: []*storage.AggregatorBallot{
			{VoteID: voteID1, Address: big.NewInt(1), Weight: big.NewInt(1)},
			{VoteID: voteID2, Address: big.NewInt(2), Weight: big.NewInt(1)},
		},
	}
	c.Assert(stg.PushAggregatorBatch(batch), qt.IsNil)

	seq := &Sequencer{
		stg: stg,
		contractsResolver: &testContractsResolver{
			contractsByProcess: map[types.ProcessID]*web3.Contracts{processID: {}},
		},
		processIDs: NewProcessIDMap(),
		// censusProofValidator does not yet exist on Sequencer — this is the TDD failing field.
		censusProofValidator: func(pid types.ProcessID, ballot *storage.AggregatorBallot) error {
			if ballot.VoteID == voteID2 {
				return errors.New("address not in census tree")
			}
			return nil
		},
	}
	c.Assert(seq.processIDs.Add(processID), qt.IsTrue)

	seq.processPendingTransitions()

	// A new batch containing only voteID2 must have been re-enqueued.
	requeued, batchID, err := stg.NextAggregatorBatch(processID)
	c.Assert(err, qt.IsNil, qt.Commentf("expected a re-enqueued batch for the failing vote"))
	c.Assert(requeued.Ballots, qt.HasLen, 1,
		qt.Commentf("re-enqueued batch must contain exactly the one failing vote"))
	c.Assert(requeued.Ballots[0].VoteID, qt.Equals, voteID2,
		qt.Commentf("re-enqueued ballot must be voteID2 whose proof failed"))
	c.Assert(stg.MarkAggregatorBatchDone(batchID), qt.IsNil)

	// voteID2 must NOT be in the terminal error state — it was re-queued for retry.
	status, err := stg.VoteIDStatus(processID, voteID2)
	if err == nil {
		c.Assert(status, qt.Not(qt.Equals), storage.VoteIDStatusError,
			qt.Commentf("re-queued vote must not be in terminal error state"))
	}
	// ErrNotFound is acceptable: the vote may not have been explicitly tracked yet.
}

// TestProcessPendingTransitions_AllProofsFail_AllVotesRequeued verifies that
// when every ballot in the batch fails census proof validation, each ballot is
// individually re-enqueued and none is marked as VoteIDStatusError.
func TestProcessPendingTransitions_AllProofsFail_AllVotesRequeued(t *testing.T) {
	c := qt.New(t)
	stg := newTestSequencerStorage(t)
	defer stg.Close()

	processID := testutil.RandomProcessID()
	ensureSequencerTestProcess(t, stg, processID)

	voteID1 := testutil.RandomVoteID()
	voteID2 := testutil.RandomVoteID()

	batch := &storage.AggregatorBallotBatch{
		ProcessID: processID,
		Ballots: []*storage.AggregatorBallot{
			{VoteID: voteID1, Address: big.NewInt(1), Weight: big.NewInt(1)},
			{VoteID: voteID2, Address: big.NewInt(2), Weight: big.NewInt(1)},
		},
	}
	c.Assert(stg.PushAggregatorBatch(batch), qt.IsNil)

	seq := &Sequencer{
		stg: stg,
		contractsResolver: &testContractsResolver{
			contractsByProcess: map[types.ProcessID]*web3.Contracts{processID: {}},
		},
		processIDs: NewProcessIDMap(),
		// censusProofValidator does not yet exist on Sequencer — this is the TDD failing field.
		censusProofValidator: func(pid types.ProcessID, ballot *storage.AggregatorBallot) error {
			return errors.New("address not in census tree")
		},
	}
	c.Assert(seq.processIDs.Add(processID), qt.IsTrue)

	seq.processPendingTransitions()

	// Collect all re-enqueued vote IDs. With two failing votes there must be at
	// least two new batches (or one batch with both votes).
	requeuedVoteIDs := make(map[types.VoteID]bool)
	for {
		b, batchID, err := stg.NextAggregatorBatch(processID)
		if errors.Is(err, storage.ErrNoMoreElements) {
			break
		}
		c.Assert(err, qt.IsNil)
		for _, ballot := range b.Ballots {
			requeuedVoteIDs[ballot.VoteID] = true
		}
		c.Assert(stg.MarkAggregatorBatchDone(batchID), qt.IsNil)
	}

	c.Assert(requeuedVoteIDs[voteID1], qt.IsTrue,
		qt.Commentf("voteID1 must be re-enqueued when its census proof fails"))
	c.Assert(requeuedVoteIDs[voteID2], qt.IsTrue,
		qt.Commentf("voteID2 must be re-enqueued when its census proof fails"))

	// Neither vote may be in the terminal error state.
	for _, vid := range []types.VoteID{voteID1, voteID2} {
		status, err := stg.VoteIDStatus(processID, vid)
		if err == nil {
			c.Assert(status, qt.Not(qt.Equals), storage.VoteIDStatusError,
				qt.Commentf("re-queued vote must not be in terminal error state"))
		}
	}
}
