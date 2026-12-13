package gate

import "testing"

const multiPSQL = `-c "SELECT 1" -c "\d core.applications" -c "SELECT uuid, name, secret_id FROM core.applications"`

func TestKubectlGrants(t *testing.T) {
	t.Parallel()

	base := testEnv(t)
	k := "kubectl --context "

	cases := []struct {
		grants  map[string][]string
		cmd     string
		verdict string
	}{
		{nil, k + "test-stage exec x -- psql -c 'select 1'", ""},
		{map[string][]string{"test-stage": {"logs", "exec"}}, k + "test-stage exec x -- sh", Allow},
		{map[string][]string{"test-stage": {"logs"}}, k + "test-stage exec x -- sh", ""},
		{map[string][]string{"test-stage": {"logs", "db"}}, k + `test-stage exec -it x -- psql -c "select 1"`, Allow},
		{map[string][]string{"test-stage": {"logs", "db"}}, k + "test-stage exec x -- sh", ""},
		{map[string][]string{"test-stage": {"logs", "db"}}, k + "test-stage exec x -- psql -c $Q", ""},
		{map[string][]string{"test-stage": {"logs", "port-forward"}}, k + "test-stage port-forward pod/x 1:2", Allow},
		{map[string][]string{"test-stage": {"logs", "port-forward"}}, k + "test-stage exec x -- sh", ""},
		{map[string][]string{"test-stage": {"logs", "port-forward"}}, k + "test-stage-2 port-forward pod/x 1:2", ""},
		{map[string][]string{"test-prod": {"logs", "port-forward"}}, k + "test-prod port-forward pod/x 1:2", Deny},
		{nil, k + "test-prod port-forward pod/x 1:2", Deny},
		{map[string][]string{"kind-acme": {"logs", "all"}}, k + "kind-acme delete pod x", Allow},
		{map[string][]string{"kind-acme": {"logs", "all"}}, k + "kind-acme exec x -- psql -c 'select 1'", Allow},
		{map[string][]string{"kind-acme": {"logs", "all"}}, k + "kind-acme get secret x", Deny},
		{map[string][]string{"kind-acme": {"logs", "all"}}, k + "kind-acme exec x -- kubectl get secret x", Deny},
		{map[string][]string{"kind-acme": {"logs", "all"}}, k + "kind-acme -n core exec deploy/db -- psql -U u -d d " + multiPSQL, Allow},
		{map[string][]string{"test-stage": {"logs", "db"}}, k + "test-stage -n core exec deploy/db -- psql -U u -d d " + multiPSQL, Allow},
		{nil, k + "test-stage -n core exec deploy/db -- psql -U u -d d " + multiPSQL, ""},
		{map[string][]string{"test-prod": {"logs", "db"}}, k + "test-prod -n core exec deploy/db -- psql -U u -d d " + multiPSQL, Deny},
		{map[string][]string{"kind-acme": {"logs", "all"}}, k + "kind-acme apply -f x.yaml", ""},
		{map[string][]string{"kind-acme": {"logs", "all"}}, k + "test-stage delete pod x", ""},
		{map[string][]string{"kind-acme": {"logs", "all"}}, k + "kind-acme cp x:/a /tmp/b", ""},
		{map[string][]string{"kind-acme": {"logs", "all"}}, k + "kind-acme foo bar", ""},
		{map[string][]string{"kind-acme": {"logs", "all"}}, k + "kind-acme debug x", ""},
		{map[string][]string{"kind-acme": {"logs", "all"}}, k + "kind-acme create configmap c --from-file=/x/id_rsa", ""},
		{map[string][]string{"kind-acme": {"logs", "all"}}, k + "kind-acme create configmap c --from-file /x/id_rsa", ""},
		{map[string][]string{"kind-acme": {"logs", "all"}}, k + "kind-acme create configmap c --from-env-file=/x/env", ""},
		{map[string][]string{"kind-acme": {"logs", "all"}}, k + "kind-acme patch deploy d --patch-file /x/p.yaml", ""},
		{map[string][]string{"kind-acme": {"logs", "all"}}, k + "kind-acme port-forward pod/x 1:2 --address 0.0.0.0", ""},
		{map[string][]string{"test-stage": {"logs", "port-forward"}}, k + "test-stage port-forward pod/x 1:2 --address=0.0.0.0", ""},
		{map[string][]string{"test-stage": {"logs", "port-forward"}}, k + "test-stage port-forward pod/x 1:2 --address localhost", Allow},
		{map[string][]string{"test-stage": {"logs", "port-forward"}}, k + "test-stage port-forward --address 127.0.0.1,::1 pod/x 1:2", Allow},
	}

	for _, c := range cases {
		env := base
		env.KubeGrants = c.grants

		if d := Evaluate(c.cmd, env); d.Verdict != c.verdict {
			t.Errorf("%v %q: verdict %q (%s), want %q", c.grants, c.cmd, d.Verdict, d.Reason, c.verdict)
		}
	}
}
