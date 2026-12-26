package ritual.run;

import com.intellij.execution.lineMarker.ExecutorAction;
import com.intellij.execution.lineMarker.RunLineMarkerContributor;
import com.intellij.icons.AllIcons;
import com.intellij.openapi.project.DumbAware;
import com.intellij.psi.PsiComment;
import com.intellij.psi.PsiElement;
import com.intellij.psi.PsiWhiteSpace;

/** Puts the arrow for running next to the first line that is not a comment. */
public final class RitualRunMark extends RunLineMarkerContributor implements DumbAware {
  @Override
  public Info getInfo(PsiElement element) {
    if (element.getFirstChild() != null || element.getContainingFile() == null || skipped(element)) return null;
    for (PsiElement e = element.getPrevSibling(); e != null; e = e.getPrevSibling()) if (!skipped(e)) return null;
    return new Info(AllIcons.RunConfigurations.TestState.Run, ExecutorAction.getActions(), e -> "Run " + e.getContainingFile().getName());
  }

  private static boolean skipped(PsiElement e) {
    return e instanceof PsiWhiteSpace || e instanceof PsiComment;
  }
}
