// Package matrix tries voc on many small generated projects.
//
// Each project is built, vetted and tested.
// Then one .vf line at a time is sabotaged.
// The original tests must notice.
//
// Run it with a throwaway PostgreSQL container:
//
//	docker run -d --rm --name vof-matrix -e POSTGRES_PASSWORD=pw postgres:17-alpine -c max_connections=300 -c fsync=off
//	TEST_DATABASE_URL=unused MATRIX_CONTAINER=vof-matrix go test -tags matrix -timeout 60m -v ./internal/matrix
//	docker stop vof-matrix
//
// MATRIX_SEED picks another set of projects.
// MATRIX_PER_KIND sets how often each sabotage is tried (default 4).
// MATRIX_DIR keeps the generated apps for reading.
package matrix
