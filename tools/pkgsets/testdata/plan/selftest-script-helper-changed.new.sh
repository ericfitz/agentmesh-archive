# header
BLOCKS=(
	"gen-stray-file block_gen_stray uncovered server"
	"gen-hand-edited block_gen_edited uncovered server"
)
mutate_block() {
	echo two
}
# stray file
block_gen_stray() {
	touch stray
}
block_gen_edited() {
	echo edited
}
