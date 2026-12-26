# anonymize-export

Copies a data export from Google, Facebook, Instagram or Apple so that the copy has the same structure and none of the data. We use the copies to test our importers. It runs on the computer the export is on, never uses the network, and never changes the export.

    go build ./cmd/anonymize-export
    ./anonymize-export -out copy takeout-001.zip takeout-002.zip facebook-export.zip

Give it everything in one go: a person, photo or ID that appears in several files or exports becomes the same made-up one everywhere, but only within a run.

## What stays and what goes

It decides what may stay, and replaces the rest. A key, label, column heading or file name stays only if every word in it is in [vocabulary.txt](../../internal/anonymize/vocabulary.txt).

| | In the copy |
| --- | --- |
| Folders, order of keys, spacing, list lengths, true and false, zeros | the same |
| Names, email addresses, phone numbers, links, IP addresses | made up, using ranges set aside for examples |
| Text people wrote | filler |
| Dates | moved back 1 to 4 years and stretched, in the same order |
| Photos | a plain picture of the same proportions, with made-up camera, date and place if the original had them |
| Videos and iPhone photos (HEIC) | a tiny sample with a made-up date |
| Documents, audio and other types | a one-line placeholder |

Some things still show: how many messages and photos there are, how long names of files are, and the time zone offsets of dates.

## Before sharing a copy

1. Read `PRIVATE - words to check.txt`, next to the copies. It lists words that were replaced but may belong to the format. **It can hold personal words, so don't share it.** To keep some, delete the personal lines and run again with `-keep` and that file.
2. Look through the copy yourself.

The program reads its own copy back, and deletes it if it finds a longer word (8 letters or more) that it meant to replace. That catches mistakes in the program, not every way that somebody could be recognized.
