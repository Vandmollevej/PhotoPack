import SwiftUI
import Shared

@main
struct PhotoPackApp: App {
    var body: some Scene {
        WindowGroup {
            ComposeView().ignoresSafeArea()
        }
    }
}

struct ComposeView: UIViewControllerRepresentable {
    func makeUIViewController(context: Context) -> UIViewController {
        MainViewControllerKt.MainViewController(secureStore: KeychainStore())
    }

    func updateUIViewController(_ uiViewController: UIViewController, context: Context) {}
}
