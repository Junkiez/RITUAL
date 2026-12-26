package ritual;

import com.intellij.execution.configurations.PathEnvironmentVariableUtil;
import com.intellij.openapi.project.Project;
import com.intellij.openapi.util.SystemInfo;
import java.io.File;

/** Finds the compiler, for running programs and for the language server. */
public final class RitualProgram {
  private RitualProgram() {}

  /** The program 'ritual' in the project folder, by "go build", or on the PATH; null if there is none. */
  public static File find(Project project) {
    String name = SystemInfo.isWindows ? "ritual.exe" : "ritual";
    if (project.getBasePath() != null) {
      File built = new File(project.getBasePath(), name);
      if (built.isFile() && built.canExecute()) return built;
    }
    return PathEnvironmentVariableUtil.findInPath(name);
  }
}
