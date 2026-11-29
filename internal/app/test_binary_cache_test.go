package app

import "github.com/z-chenhao/assistant/tests/harness/testbinary"

var fixtureBinaries = testbinary.New("steward-app-test-bins-")

var buildTestBinary = fixtureBinaries.Build
var cleanupTestBinaryCache = fixtureBinaries.Cleanup
