fn main() {
    let mut b = itoa::Buffer::new();
    println!("{}", b.format(4u8));
}
