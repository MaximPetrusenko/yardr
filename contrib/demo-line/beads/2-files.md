Read the files named on the command line

tally reads standard input and refuses a file name. Make it read the files named as arguments instead, and count their words together as one total. With no file named it still reads standard input. A file that cannot be opened is an error: tally says so on standard error and exits with status 1.

See it work (the first file has no newline at its end, and its last word must not run into the first word of the next):

```sh
printf 'one two' > a.txt
printf 'three\n' > b.txt
go run . a.txt b.txt
```

prints `3`. Add a test; `./test` must still pass.
