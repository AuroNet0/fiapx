package observability

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"
)

// HealthcheckArg é o argumento que põe o binário em modo healthcheck
// (ex.: "api healthcheck"), usado pelo healthcheck do compose: as imagens
// distroless não têm curl nem wget.
const HealthcheckArg = "healthcheck"

const healthcheckTimeout = 3 * time.Second

// IsHealthcheck indica se o binário foi chamado em modo healthcheck.
func IsHealthcheck(args []string) bool {
	return len(args) > 1 && args[1] == HealthcheckArg
}

// CheckHealth faz GET em url e exige status 200.
func CheckHealth(ctx context.Context, client *http.Client, url string) (err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := resp.Body.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("fechar resposta: %w", cerr)
		}
	}()
	if _, err := io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16)); err != nil {
		return fmt.Errorf("ler resposta: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

// RunHealthcheck chama http://127.0.0.1:<port>/healthz e devolve o código de
// saída do processo: 0 saudável, 1 caso contrário (motivo em stderr).
func RunHealthcheck(port int, stderr io.Writer) int {
	url := "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) + "/healthz"
	ctx, cancel := context.WithTimeout(context.Background(), healthcheckTimeout)
	defer cancel()
	if err := CheckHealth(ctx, &http.Client{Timeout: healthcheckTimeout}, url); err != nil {
		// Sem onde reportar se nem o stderr aceitar a escrita; o código de saída basta.
		_, _ = fmt.Fprintf(stderr, "healthcheck %s: %v\n", url, err)
		return 1
	}
	return 0
}
