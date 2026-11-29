package sqlite

import "github.com/z-chenhao/assistant/tests/harness/testbinary"

var fixtureBinaries = testbinary.New("steward-test-bins-")

var buildTestBinary = fixtureBinaries.Build
var cleanupTestBinaryCache = fixtureBinaries.Cleanup
var ensureCachedTestBinary = fixtureBinaries.Ensure
