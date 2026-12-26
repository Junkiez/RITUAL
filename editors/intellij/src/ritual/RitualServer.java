package ritual;

import com.intellij.execution.ExecutionException;
import com.intellij.execution.configurations.GeneralCommandLine;
import com.intellij.openapi.project.Project;
import com.intellij.openapi.vfs.VirtualFile;
import com.intellij.platform.lsp.api.LspServerSupportProvider;
import com.intellij.platform.lsp.api.ProjectWideLspServerDescriptor;
import java.io.File;
import java.nio.charset.StandardCharsets;

/**
 * Starts "ritual lsp" for a project with .rit files. IntelliJ asks it for mistakes, what
 * names mean and where they come from, what could be written, and the outline.
 */
public final class RitualServer implements LspServerSupportProvider {
  @Override
  public void fileOpened(Project project, VirtualFile file, LspServerStarter starter) {
    if (file.getFileType() != RitualFileType.INSTANCE) return;
    File compiler = RitualProgram.find(project);
    if (compiler != null) starter.ensureServerStarted(new Descriptor(project, compiler));
  }

  private static final class Descriptor extends ProjectWideLspServerDescriptor {
    private final File compiler;

    Descriptor(Project project, File compiler) {
      super(project, "Ritual");
      this.compiler = compiler;
    }

    @Override
    public boolean isSupportedFile(VirtualFile file) {
      return file.getFileType() == RitualFileType.INSTANCE;
    }

    @Override
    public GeneralCommandLine createCommandLine() throws ExecutionException {
      return new GeneralCommandLine(compiler.getPath(), "lsp").withCharset(StandardCharsets.UTF_8);
    }
  }
}
