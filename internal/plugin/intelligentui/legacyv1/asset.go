package legacyv1

import _ "embed"

//go:embed cards-worker.js
var cardsWorker string

// CardsWorker returns the original bytes for historical reads and package versions that adopt them.
func CardsWorker() string { return cardsWorker }
