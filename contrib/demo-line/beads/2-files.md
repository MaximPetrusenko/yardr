Read the files named on the command line

tally reads standard input and refuses a file name. Make it read the files named as arguments instead, and count their words together as one total. With no file named it still reads standard input. Between two files, add nothing when the first ends in white space, and one space when it does not: a space keeps words apart without adding a newline, so line counts stay exact too. A file that cannot be opened is an error: tally says so on standard error and exits with status 1.

See it work (the first file has no newline at its end, and its last word must not run into the first word of the next):

```sh
printf 'one two' > a.txt
printf 'three\n' > b.txt
go run . a.txt b.txt
```

prints `3`, and with `printf 'x\n' > one.txt`, `go run . -l one.txt` prints `1` once `-l` exists. Add a test; `./test` must still pass.
