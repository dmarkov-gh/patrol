package patrol

import (
	"context"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"time"

	"patrol/internal/awake"
	"patrol/internal/dashboard"
	"patrol/internal/web"
)

// sinceDrift is how many seconds a holder's Since moves between readings of an unchanged holder: awake.Parse derives it from now.
const sinceDrift = 2

// refreshAwake reads `pmset -g assertions` for what keeps the Mac awake; a failed read shows as the view's Error.
func (p *Patrol) refreshAwake(ctx context.Context) error {
	v := &web.AwakeView{At: time.Now().Unix()}

	out, err := exec.CommandContext(ctx, "pmset", "-g", "assertions").Output()
	if err == nil {
		var holders []awake.Holder

		if holders, err = awake.Parse(out, time.Now()); err == nil {
			v.Holders = make([]web.AwakeHolder, 0, len(holders))

			for _, h := range holders {
				v.Holders = append(v.Holders, web.AwakeHolder(h))
			}
		}
	}

	if err != nil {
		v.Error = strings.TrimSpace(err.Error())
	}

	publishAwake(p.board, v)

	return nil
}

// publishAwake puts v on the board unless it differs from the board's view only by At or by a Since within sinceDrift.
func publishAwake(b *dashboard.Keeper, v *web.AwakeView) {
	same := false

	b.View(func(n *dashboard.Board) { same = sameAwake(n.Awake, v) })

	if !same {
		b.Update(func(n *dashboard.Board) { n.Awake = v })
	}
}

func sameAwake(a, b *web.AwakeView) bool {
	if a == nil || b == nil {
		return a == b
	}

	return a.Error == b.Error && slices.EqualFunc(a.Holders, b.Holders, func(x, y web.AwakeHolder) bool {
		d := x.Since - y.Since
		x.Since = y.Since

		return d >= -sinceDrift && d <= sinceDrift && reflect.DeepEqual(x, y)
	})
}
