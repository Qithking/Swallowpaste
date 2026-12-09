//! 手动验证：arboard 在 macOS 上能否读取 Finder 复制的文件路径
use arboard::Clipboard;

fn main() {
    let mut cb = Clipboard::new().expect("Clipboard::new");

    // 先试 text
    let text_result = cb.get().text();
    println!("text(): {:?}", text_result);

    // 再试 file_list
    let file_result = cb.get().file_list();
    println!("file_list(): {:?}", file_result);

    // 再试 image
    let image_result = cb.get().image();
    println!("image(): {:?}", image_result.as_ref().map(|_| "Ok(..)"));

    // 等待用户复制文件
    println!("\n请在 Finder 中复制一个文件，然后按 Enter 继续...");
    let mut input = String::new();
    std::io::stdin().read_line(&mut input).ok();

    // 再次读取
    let text_result = cb.get().text();
    println!("after copy - text(): {:?}", text_result);

    let file_result = cb.get().file_list();
    println!("after copy - file_list(): {:?}", file_result);

    if let Ok(ref paths) = file_result {
        for (i, p) in paths.iter().enumerate() {
            println!("  file[{}]: {:?}", i, p);
            if let Ok(meta) = std::fs::metadata(p) {
                println!("    size: {} bytes", meta.len());
            }
        }
    }
}
