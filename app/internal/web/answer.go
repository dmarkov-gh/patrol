package web

// Reply is patrol's verdict on a page post; ID names the outcome of a command it ran.
type Reply struct {
	OK    bool   `json:"ok"`
	Flash string `json:"flash"`
	ID    string `json:"id,omitempty"`
}

// IssueReply is a filed issue's id.
type IssueReply struct {
	Reply `tstype:",extends"`

	Issue int64 `json:"issue"`
}

// PairReply is an opened pairing: the URL with its key and when it ends.
type PairReply struct {
	Reply `tstype:",extends"`

	URL     string `json:"url"`
	Expires int64  `json:"expires"`
}

// ClaimReply is the code of a claimed pairing.
type ClaimReply struct {
	Reply `tstype:",extends"`

	Code string `json:"code"`
}

// PollReply is the state of a claim.
type PollReply struct {
	Reply `tstype:",extends"`

	State string `json:"state"`
}

// PasskeyReply is what every passkey prompt of the phone takes.
type PasskeyReply struct {
	Reply `tstype:",extends"`

	Challenge string `json:"challenge"`
	RP        string `json:"rp"`
}

// PasskeyOptionsReply is what the phone creates its passkey with.
type PasskeyOptionsReply struct {
	PasskeyReply `tstype:",extends"`

	Handle string `json:"handle"`
	Name   string `json:"name"`
}

// PasskeyChallengeReply is what the phone signs an action with.
type PasskeyChallengeReply struct {
	PasskeyReply `tstype:",extends"`

	Credential string `json:"credential"`
}
